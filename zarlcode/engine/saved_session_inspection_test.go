package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

type savedReader struct {
	state             db.SessionResumeState
	summaries         []db.CheckpointSummary
	stateErr, listErr error
	reads, lists      int
}

func (r *savedReader) GetSessionResumeState(_ context.Context, _ string) (db.SessionResumeState, error) {
	r.reads++
	return r.state, r.stateErr
}
func (r *savedReader) ListSessionCheckpoints(_ context.Context, _ string) ([]db.CheckpointSummary, error) {
	r.lists++
	return r.summaries, r.listErr
}

func savedFixture(t *testing.T) *savedReader {
	t.Helper()
	b := transcript.NewBuilder()
	b.AddUser("private user history")
	thread := b.Thread()
	records, err := thread.RecordsSince(0)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]db.TranscriptEntry, len(records))
	for i, v := range records {
		entries[i] = db.TranscriptEntry{Sequence: v.Sequence, EntryID: v.ID, ParentID: v.ParentID, TurnID: v.TurnID, Kind: v.Kind, Revision: v.Revision, PayloadJSON: v.Payload}
	}
	pending, err := draft.EncodeWithAttachments("pending private input", []llm.ContentPart{{Type: llm.ContentTypeText, Text: "private attachment"}})
	if err != nil {
		t.Fatal(err)
	}
	return &savedReader{state: db.SessionResumeState{Session: db.SessionRecord{ID: "s1", Workspace: "/test", PendingJSON: pending, ContextJSON: []byte("invalid context with private key")}, Transcript: &db.SessionTranscript{SessionID: "s1", Revision: thread.Revision(), FormatVersion: db.SessionTranscriptFormatVersion, Entries: entries}}, summaries: []db.CheckpointSummary{{ID: "c1", SourceRevision: thread.Revision()}}}
}
func TestInspectSavedSessionReadOnly(t *testing.T) {
	r := savedFixture(t)
	original := append([]byte(nil), r.state.Transcript.Entries[0].PayloadJSON...)
	for range 2 {
		got, err := engine.InspectSavedSession(t.Context(), r, "s1", "/test")
		if err != nil {
			t.Fatal(err)
		}
		if !got.HasTranscript || got.Thread.Entries()[0].Payload.Text != "private user history" || got.UnfinishedEntries != 0 || !got.DraftAvailable || got.PendingText != "pending private input" || !got.ListingAvailable || len(got.Checkpoints) != 1 {
			t.Fatalf("unexpected inspection: %+v", got)
		}
		got.Checkpoints[0].ID = "changed"
		got.PendingAttachments[0].Text = "changed"
		entries := got.Thread.Entries()
		entries[0].Payload.Text = "changed"
	}
	if r.reads != 2 || r.lists != 2 || r.summaries[0].ID != "c1" || string(r.state.Transcript.Entries[0].PayloadJSON) != string(original) {
		t.Fatal("inspection mutated source or skipped reads")
	}
}
func TestInspectSavedSessionAvailabilityAndRejection(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		change                  func(*savedReader)
		want                    error
		draft, listing, history bool
	}{
		{name: "draft only", change: func(r *savedReader) { r.state.Transcript = nil }, draft: true, listing: true},
		{name: "present empty", change: func(r *savedReader) { r.state.Transcript.Entries = nil; r.state.Transcript.Revision = 0 }, draft: true, listing: true, history: true},
		{name: "unsupported draft", change: func(r *savedReader) { r.state.Session.PendingJSON = []byte(`{"secret":"private canary"}`) }, listing: true, history: true},
		{name: "listing unavailable", change: func(r *savedReader) { r.listErr = errors.New("private SQL canary") }, draft: true, history: true},
		{name: "foreign workspace", change: func(r *savedReader) { r.state.Session.Workspace = "/foreign" }, want: transcript.ErrInvalidCheckpoint},
		{name: "future format", change: func(r *savedReader) { r.state.Transcript.FormatVersion++ }, want: transcript.ErrInvalidCheckpoint},
		{name: "corrupt history", change: func(r *savedReader) { r.state.Transcript.Entries[0].PayloadJSON = []byte("private corrupt canary") }, want: transcript.ErrInvalidCheckpoint},
		{name: "not found", change: func(r *savedReader) { r.stateErr = db.ErrNotFound }, want: db.ErrNotFound},
		{name: "canceled", change: func(r *savedReader) { r.stateErr = context.Canceled }, want: context.Canceled},
		{name: "storage error sanitized", change: func(r *savedReader) { r.stateErr = errors.New("private SQL canary") }, want: engine.ErrSavedSessionInspectionUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := savedFixture(t)
			tc.change(r)
			got, err := engine.InspectSavedSession(t.Context(), r, "s1", "/test")
			if tc.want != nil {
				if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private") {
					t.Fatalf("error: %v", err)
				}
				if r.lists != 0 {
					t.Fatal("listed after rejection")
				}
				return
			}
			if err != nil || got.HasTranscript != tc.history || got.DraftAvailable != tc.draft || got.ListingAvailable != tc.listing {
				t.Fatalf("result: %+v, %v", got, err)
			}
		})
	}
}
