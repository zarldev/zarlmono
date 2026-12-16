package engine_test

import (
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestPrepareSavedSessionValidatesStoredBindings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		edit func(*db.SessionResumeState)
		want error
	}{
		{"row identity", func(s *db.SessionResumeState) { s.Session.ID = "another" }, engine.ErrSavedSession},
		{"workspace", func(s *db.SessionResumeState) { s.Session.Workspace = "/private-other" }, engine.ErrSavedSessionWorkspace},
		{"transcript identity", func(s *db.SessionResumeState) { s.Transcript.SessionID = "another" }, transcript.ErrInvalidCheckpoint},
		{"zero transcript format", func(s *db.SessionResumeState) { s.Transcript.FormatVersion = 0 }, transcript.ErrInvalidCheckpoint},
		{"future transcript format", func(s *db.SessionResumeState) { s.Transcript.FormatVersion = db.SessionTranscriptFormatVersion + 1 }, transcript.ErrInvalidCheckpoint},
		{"missing history", func(s *db.SessionResumeState) { s.Transcript = nil; s.Session.HasDraft = false }, engine.ErrSavedSessionTranscriptMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			state := preparedFixture()
			tc.edit(&state)
			_, err := engine.PrepareSavedSession(state, "session", "/work")
			if !errors.Is(err, tc.want) {
				t.Fatalf("preparation classification = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPrepareSavedSessionStagesEmptyAssistantRepair(t *testing.T) {
	t.Parallel()
	state := preparedFixture()
	state.Session.HasDraft = false
	state.Transcript.Revision = 1
	state.Transcript.Entries = []db.TranscriptEntry{{Sequence: 1, EntryID: "empty", Kind: "assistant_message", Revision: 1, PayloadJSON: []byte(`{}`)}}
	prepared, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := prepared.Snapshot()
	entries := snapshot.Transcript.Entries()
	if !snapshot.RecoveryNeeded || snapshot.StoredRevision != 1 || snapshot.Transcript.Revision() != 2 || len(entries) != 1 || !entries[0].Payload.Interrupted {
		t.Fatal("FromRecords repair was not staged against the original stored revision")
	}
	if state.Transcript.Revision != 1 || len(state.Transcript.Entries) != 1 || string(state.Transcript.Entries[0].PayloadJSON) != `{}` {
		t.Fatal("preparation changed the supplied stored state")
	}
	state.Transcript.Revision = snapshot.Transcript.Revision()
	state.Transcript.Entries[0].Revision = snapshot.Transcript.Revision()
	state.Transcript.Entries[0].PayloadJSON = []byte(`{"interrupted":true}`)
	again, err := engine.PrepareSavedSession(state, "session", "/work")
	if err != nil || again.Snapshot().RecoveryNeeded {
		t.Fatalf("preparation repeated an already committed repair: %v", err)
	}
}
