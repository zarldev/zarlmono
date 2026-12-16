package engine_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func prepareContractExact(t *testing.T, state *db.SessionResumeState, messages []llm.Message, target rewind.Target, initial rewind.InitialContinuation) {
	t.Helper()
	data, err := rewind.EncodeResume(state.Transcript.Revision, messages, target, "", 0, initial)
	if err != nil {
		t.Fatal(err)
	}
	state.Session.ContextJSON = data
	state.Session.Provider, state.Session.Model = target.Provider, target.Model
}

func TestPrepareSavedSessionExactOpaqueContextOwnership(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		text    string
		version uint64
	}{
		{"v1", "ordinary text", 1},
		{"v2", "opaque\xff\x00text", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			state := preparedFixture()
			// An initial branch permits a nonempty exact context at revision zero.
			initial := rewind.InitialContinuation{CheckpointID: "checkpoint", CheckpointChecksum: "checksum"}
			state.Branch = &db.SessionBranch{SessionID: "session", SourceCheckpointID: initial.CheckpointID, CheckpointChecksum: initial.CheckpointChecksum}
			nested := "nested"
			if tc.version == 2 {
				nested += "\xff"
			}
			messages := []llm.Message{{Role: llm.RoleUser, Content: tc.text, Parts: []llm.ContentPart{
				llm.TextPart(tc.text), llm.TextPart(nested), {Type: llm.ContentTypeImage, Image: &llm.ImageData{DataURI: "data:image/png;base64,YQ==", MIMEType: "image/png"}},
			}}}
			target := rewind.Target{Provider: "openai", Model: "model", Window: 8192, Reserve: 512, PlanMode: true}
			prepareContractExact(t, &state, messages, target, initial)
			decoded, err := rewind.DecodeResume(state.Session.ContextJSON)
			if err != nil || decoded.Version != tc.version {
				t.Fatalf("wrong encoded version: %v, %d", err, decoded.Version)
			}
			prepared, err := engine.PrepareSavedSession(state, "session", "/work")
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range [][]byte{state.Session.ContextJSON, state.Session.PendingJSON, state.Session.PlanJSON} {
				if len(b) != 0 {
					b[0] = 'x'
				}
			}
			first := prepared.Snapshot()
			if !reflect.DeepEqual(first.Context, messages) || !reflect.DeepEqual(first.ExactHead.Context, messages) || first.ExactHead.Target != target || first.ExactHead.InitialContinuation != initial || !first.Continuation {
				t.Fatalf("exact metadata or bytes lost: %+v", first.ExactHead)
			}
			first.Context[0].Parts[2].Image.DataURI = "changed"
			first.Context[0].Content = "changed"
			first.ExactHead.Context[0].Parts[0].Text = "changed"
			first.ExactHead.Target.Model = "changed"
			second := prepared.Snapshot()
			if !reflect.DeepEqual(second.Context, messages) || !reflect.DeepEqual(second.ExactHead.Context, messages) || second.ExactHead.Target != target {
				t.Fatal("snapshot aliases prior snapshot or stored input")
			}
		})
	}
}

func TestPrepareSavedSessionTargetAndBranchAdmission(t *testing.T) {
	t.Parallel()
	initial := rewind.InitialContinuation{CheckpointID: "checkpoint", CheckpointChecksum: "checksum"}
	for _, tc := range []struct {
		name   string
		change func(*db.SessionResumeState)
		want   error
	}{
		{"matching branch and saved policy", func(*db.SessionResumeState) {}, nil},
		{"different provider", func(s *db.SessionResumeState) { s.Session.Provider = "anthropic" }, rewind.ErrTarget},
		{"different model", func(s *db.SessionResumeState) { s.Session.Model = "other" }, rewind.ErrTarget},
		{"missing branch", func(s *db.SessionResumeState) { s.Branch = nil }, rewind.ErrInvalid},
		{"different branch checkpoint", func(s *db.SessionResumeState) { s.Branch.SourceCheckpointID = "other" }, rewind.ErrInvalid},
		{"different branch checksum", func(s *db.SessionResumeState) { s.Branch.CheckpointChecksum = "other" }, rewind.ErrInvalid},
		{"different branch session", func(s *db.SessionResumeState) { s.Branch.SessionID = "other" }, rewind.ErrInvalid},
		{"legacy branch downgrade", func(s *db.SessionResumeState) { s.Session.ContextJSON = []byte("[]") }, rewind.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			state := preparedFixture()
			state.Branch = &db.SessionBranch{SessionID: "session", SourceCheckpointID: initial.CheckpointID, CheckpointChecksum: initial.CheckpointChecksum}
			target := rewind.Target{Provider: "openai", Model: "model", CodexEffort: "high", Window: 4096}
			prepareContractExact(t, &state, nil, target, initial)
			tc.change(&state)
			prepared, err := engine.PrepareSavedSession(state, "session", "/work")
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("want %v, got %v", tc.want, err)
				}
				var classified *engine.SavedSessionPreparationError
				if !errors.As(err, &classified) || classified.ExactAttempt() != !bytes.Equal(state.Session.ContextJSON, []byte("[]")) {
					t.Fatalf("classification: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if prepared.Snapshot().ExactHead.Target != target {
				t.Fatal("saved policy or target lost")
			}
		})
	}
}

func TestPrepareSavedSessionMalformedPlanDraftAndMCP(t *testing.T) {
	t.Parallel()
	for _, exact := range []bool{false, true} {
		for _, field := range []string{"plan", "draft"} {
			t.Run(field+map[bool]string{false: " legacy", true: " exact"}[exact], func(t *testing.T) {
				t.Parallel()
				state := preparedFixture()
				if exact {
					prepareContractExact(t, &state, nil, rewind.Target{Provider: "openai", Model: "model"}, rewind.InitialContinuation{})
				}
				secret := []byte(`{"private":"hidden"}`)
				if field == "plan" {
					state.Session.PlanJSON = []byte(`{"steps":INVALID,"private":"hidden"}`)
				} else {
					state.Session.PendingJSON = bytes.Clone(secret)
				}
				prepared, err := engine.PrepareSavedSession(state, "session", "/work")
				if exact {
					if !errors.Is(err, rewind.ErrInvalid) || strings.Contains(err.Error(), "hidden") {
						t.Fatalf("unsafe exact error: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				s := prepared.Snapshot()
				if field == "plan" && s.PlanAvailable || field == "draft" && (s.DraftAvailable || !bytes.Equal(s.RejectedDraftJSON, secret)) {
					t.Fatalf("legacy fallback: %+v", s)
				}
				if field == "draft" {
					state.Session.PendingJSON[0] = 'x'
					s.RejectedDraftJSON[0] = 'x'
					if !bytes.Equal(prepared.Snapshot().RejectedDraftJSON, secret) {
						t.Fatal("rejected bytes aliased")
					}
				}
			})
		}
	}
	state := preparedFixture()
	state.Session.MCPActivationsJSON = []byte(`{"version":1,"tools":[{"server":"private-hidden"}]}`)
	_, err := engine.PrepareSavedSession(state, "session", "/work")
	if !errors.Is(err, engine.ErrMCPActivations) || strings.Contains(err.Error(), "private-hidden") {
		t.Fatalf("MCP identity leak: %v", err)
	}
}

func TestPrepareSavedSessionDraftAttachmentsOwned(t *testing.T) {
	t.Parallel()
	state := preparedFixture()
	parts := []llm.ContentPart{{Type: llm.ContentTypeImage, Image: &llm.ImageData{DataURI: "data:image/png;base64,YQ==", MIMEType: "image/png"}}}
	var err error
	state.Session.PendingJSON, err = draft.EncodeWithAttachments("draft", parts)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil {
		t.Fatal(err)
	}
	state.Session.PendingJSON[0] = 'x'
	first := prepared.Snapshot()
	if first.DraftText != "draft" || !reflect.DeepEqual(first.DraftAttachments, parts) {
		t.Fatalf("draft lost: %+v", first)
	}
	first.DraftAttachments[0].Image.DataURI = "changed"
	if !reflect.DeepEqual(prepared.Snapshot().DraftAttachments, parts) {
		t.Fatal("attachments aliased")
	}
}

// Ensure fixtures use the public transcript checkpoint codec rather than private rows.
func prepareContractTranscript(t *testing.T, state *db.SessionResumeState) {
	t.Helper()
	builder := transcript.NewBuilder()
	builder.AddUser("prompt")
	records, err := builder.Thread().RecordsSince(0)
	if err != nil {
		t.Fatal(err)
	}
	state.Transcript.Revision = builder.Thread().Revision()
	for _, record := range records {
		state.Transcript.Entries = append(state.Transcript.Entries, db.TranscriptEntry{Sequence: record.Sequence, EntryID: record.ID, ParentID: record.ParentID, TurnID: record.TurnID, Kind: record.Kind, Revision: record.Revision, PayloadJSON: record.Payload})
	}
}

func TestPrepareSavedSessionSettledTranscriptRevision(t *testing.T) {
	t.Parallel()
	state := preparedFixture()
	prepareContractTranscript(t, &state)
	messages := []llm.Message{{Role: llm.RoleUser, Content: "prompt"}}
	data, err := rewind.EncodeResume(state.Transcript.Revision, messages, rewind.Target{Provider: "openai", Model: "model"}, "turn", state.Transcript.Revision, rewind.InitialContinuation{})
	if err != nil {
		t.Fatal(err)
	}
	state.Session.ContextJSON = data
	prepared, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil {
		t.Fatal(err)
	}
	snap := prepared.Snapshot()
	if snap.StoredRevision != state.Transcript.Revision || snap.RecoveryNeeded || snap.ExactHead.SettledTurnID != "turn" {
		t.Fatalf("settled transcript: %+v", snap)
	}
	state.Transcript.Entries[0].PayloadJSON[0] = 'x'
	if prepared.Snapshot().Transcript.IsEmpty() {
		t.Fatal("stored transcript aliased")
	}
}
