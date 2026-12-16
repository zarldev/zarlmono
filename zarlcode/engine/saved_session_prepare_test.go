package engine_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/db"
)

func preparedFixture() db.SessionResumeState {
	return db.SessionResumeState{Session: db.SessionRecord{
		ID: "session", Workspace: "/work", Provider: "openai", Model: "model",
		ContextJSON: []byte("[]"), PendingJSON: []byte("[]"), HasDraft: true,
		PlanJSON: []byte(`{"steps":[{"step":"first","status":"pending"}]}`),
	}, Transcript: &db.SessionTranscript{SessionID: "session", FormatVersion: db.SessionTranscriptFormatVersion}}
}

func TestPrepareSavedSessionIsolationAndAbsence(t *testing.T) {
	t.Parallel()
	state := preparedFixture()
	prepared, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil {
		t.Fatal(err)
	}
	state.Session.PlanJSON[0] = 'x'
	first := prepared.Snapshot()
	if first.ExactHead != nil || !first.TranscriptPresent || first.RecoveryNeeded || first.StoredRevision != 0 {
		t.Fatalf("unexpected preparation: %+v", first)
	}
	if len(first.Plan.Steps) != 1 {
		t.Fatalf("plan lost: %+v", first.Plan)
	}
	first.Plan.Steps[0].Text = "changed"
	second := prepared.Snapshot()
	if second.Plan.Steps[0].Text != "first" {
		t.Fatalf("plan aliases snapshot: %+v", second.Plan)
	}
	state = preparedFixture()
	state.Transcript = nil
	prepared, err = engine.PrepareSavedSession(state, "session", "/work")
	if err != nil || prepared.Snapshot().TranscriptPresent {
		t.Fatalf("draft-only: %v", err)
	}
	state.Session.ContextJSON = []byte(`[{"role":"user","content":"invisible history"}]`)
	legacy, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil {
		t.Fatalf("legacy context with draft: %v", err)
	}
	if got := legacy.Snapshot(); got.TranscriptPresent || !got.Transcript.IsEmpty() || len(got.Context) != 1 {
		t.Fatal("expected preserved legacy context without fabricated transcript")
	}
}

func TestPrepareSavedSessionExactDraftRequiresTranscript(t *testing.T) {
	t.Parallel()
	state := preparedFixture()
	exact, err := rewind.EncodeResume(0, nil, rewind.Target{Provider: "openai", Model: "model"}, "", 0, rewind.InitialContinuation{})
	if err != nil {
		t.Fatal(err)
	}
	state.Session.ContextJSON = exact
	state.Session.PendingJSON = []byte(`{"text":"unsubmitted"}`)
	if _, err := engine.PrepareSavedSession(state, "session", "/work"); err != nil {
		t.Fatalf("exact draft with present transcript: %v", err)
	}
	state.Transcript = nil
	_, err = engine.PrepareSavedSession(state, "session", "/work")
	classified, ok := errors.AsType[*engine.SavedSessionPreparationError](err)
	if !errors.Is(err, rewind.ErrInvalid) || !ok || !classified.ExactAttempt() {
		t.Fatalf("missing exact transcript with draft: %v", err)
	}
}

func TestPrepareSavedSessionExactAttemptClassification(t *testing.T) {
	t.Parallel()
	state := preparedFixture()
	state.Session.ContextJSON = []byte(`{"rewind_resume_version":99,"private":"hidden"}`)
	state.Session.Workspace = "/wrong"
	_, err := engine.PrepareSavedSession(state, "session", "/work")
	var classified *engine.SavedSessionPreparationError
	if !errors.As(err, &classified) || !classified.ExactAttempt() || !errors.Is(err, engine.ErrSavedSession) {
		t.Fatalf("classification: %v", err)
	}
	if strings.Contains(err.Error(), "hidden") || strings.Contains(err.Error(), "/wrong") {
		t.Fatal(err)
	}
	state.Session.Workspace = "/work"
	_, err = engine.PrepareSavedSession(state, "session", "/work")
	if !errors.Is(err, rewind.ErrInvalid) {
		t.Fatalf("exact decoder identity: %v", err)
	}
	state.Session.ContextJSON = []byte("[]")
	state.Session.PlanJSON = []byte(`{"steps":INVALID}`)
	prepared, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil || prepared.Snapshot().PlanAvailable {
		t.Fatalf("legacy degradation: %v", err)
	}
	state.Session.PlanJSON = []byte(`{"steps":[{"step":"do not publish"},false]}`)
	prepared, err = engine.PrepareSavedSession(state, "session", "/work")
	if err != nil || prepared.Snapshot().PlanAvailable || len(prepared.Snapshot().Plan.Steps) != 0 {
		t.Fatalf("partial plan published: %v", err)
	}
	state.Session.PendingJSON = []byte(`{"private":"hidden"}`)
	prepared, err = engine.PrepareSavedSession(state, "session", "/work")
	if err != nil || string(prepared.Snapshot().RejectedDraftJSON) != string(state.Session.PendingJSON) {
		t.Fatalf("rejected draft: %v", err)
	}
}

func TestPrepareSavedSessionStrictExactAndLegacyRepair(t *testing.T) {
	t.Parallel()
	state := preparedFixture()
	state.Session.HasDraft = false
	state.Session.ContextJSON = []byte("[]")
	state.Transcript.Revision = 1
	state.Transcript.Entries = []db.TranscriptEntry{{Sequence: 1, EntryID: "entry", Kind: "assistant_message", Revision: 1, PayloadJSON: []byte(`{"text":"partial"}`)}}
	prepared, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil {
		t.Fatal(err)
	}
	if !prepared.Snapshot().RecoveryNeeded || prepared.Snapshot().StoredRevision != 1 {
		t.Fatalf("repair not staged: %+v", prepared.Snapshot())
	}
	if state.Transcript.Revision != 1 || string(state.Transcript.Entries[0].PayloadJSON) != `{"text":"partial"}` {
		t.Fatal("input mutated")
	}
	exact, err := rewind.EncodeResume(0, nil, rewind.Target{Provider: "openai", Model: "model"}, "", 0, rewind.InitialContinuation{})
	if err != nil {
		t.Fatal(err)
	}
	state.Session.ContextJSON = exact
	_, err = engine.PrepareSavedSession(state, "session", "/work")
	if !errors.Is(err, rewind.ErrInvalid) || !errors.Is(err, transcript.ErrCheckpointUnsettled) {
		t.Fatalf("exact unsettled identity: %v", err)
	}
}
