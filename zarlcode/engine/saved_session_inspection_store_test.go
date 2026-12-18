package engine_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestInspectSavedSessionDoesNotRepairOrActivateStoredHistory(t *testing.T) {
	t.Parallel()
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	pending, err := draft.EncodeWithAttachments("protected input", []llm.ContentPart{{Type: llm.ContentTypeText, Text: "owned attachment"}})
	if err != nil {
		t.Fatal(err)
	}
	record := db.SessionRecord{ID: "inspected", Workspace: "/workspace", Provider: "openai", Model: "saved-model",
		ContextJSON: []byte("PRIVATE invalid model context"), PendingJSON: pending, CreatedAt: time.Unix(1, 0).UTC()}
	entries := []db.TranscriptEntry{
		{Sequence: 1, EntryID: "prompt", TurnID: "turn", Kind: "user_message", Revision: 1, PayloadJSON: []byte(`{"text":"saved request"}`)},
		{Sequence: 2, EntryID: "answer", TurnID: "turn", Kind: "assistant_message", Revision: 2, PayloadJSON: []byte(`{"text":"partial answer"}`)},
	}
	if err := store.CommitCompletedTurn(t.Context(), record, db.TranscriptUpdate{
		SessionID: record.ID, Workspace: record.Workspace, Revision: 2, Entries: entries,
	}); err != nil {
		t.Fatal(err)
	}
	other := db.SessionRecord{ID: "active-other", Workspace: record.Workspace, ContextJSON: []byte("[]"), CreatedAt: time.Unix(2, 0).UTC()}
	if err := store.SaveActiveSession(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	before, err := store.GetSessionResumeState(t.Context(), record.ID)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := engine.InspectSavedSession(t.Context(), store, record.ID, record.Workspace)
		if err != nil {
			t.Fatal(err)
		}
		if !got.HasTranscript || got.Thread.Revision() != 2 || got.UnfinishedEntries != 1 || got.ContentVersion != before.ContentVersion ||
			!got.DraftAvailable || got.PendingText != "protected input" || len(got.PendingAttachments) != 1 || !got.ListingAvailable {
			t.Fatal("inspection did not preserve the unresolved saved boundary")
		}
		if _, err := got.Thread.CaptureCheckpoint(); !errors.Is(err, transcript.ErrCheckpointUnsettled) {
			t.Fatalf("inspection repaired or qualified unfinished history: %v", err)
		}
		got.PendingAttachments[0].Text = "mutated caller copy"
	}
	after, err := store.GetSessionResumeState(t.Context(), record.ID)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("inspection changed stored session, transcript or version: %v", err)
	}
	active, err := store.GetSettingExact(t.Context(), record.Workspace, "active_session")
	if err != nil || active != other.ID {
		t.Fatalf("inspection changed active selection: %q: %v", active, err)
	}
}
