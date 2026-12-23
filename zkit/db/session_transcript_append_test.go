package db_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestTranscriptHistoryAppendReusesVerifiedPrefix(t *testing.T) {
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	const prefix = 80
	entries := make([]db.TranscriptEntry, prefix)
	for i := range entries {
		entries[i] = db.TranscriptEntry{Sequence: uint64(i + 1), EntryID: fmt.Sprintf("e%d", i+1), Kind: "message", PayloadJSON: []byte(`{"text":"unchanged"}`), Revision: 1}
	}
	if err := store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "append", Workspace: "/workspace", Revision: 1, Entries: entries}); err != nil {
		t.Fatal(err)
	}
	var oldHead, stateID string
	if err := store.DB().QueryRowContext(t.Context(), `SELECT head FROM session_history_heads WHERE session_id = 'append' AND kind = 'transcript'`).Scan(&oldHead); err != nil {
		t.Fatal(err)
	}
	if err := store.DB().QueryRowContext(t.Context(), `SELECT id FROM session_history_values LIMIT 1`).Scan(&stateID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(t.Context(), `CREATE TABLE node_insert_attempts (id TEXT); CREATE TRIGGER count_nodes BEFORE INSERT ON session_history_nodes BEGIN INSERT INTO node_insert_attempts VALUES (NEW.id); END;`); err != nil {
		t.Fatal(err)
	}
	added := db.TranscriptEntry{Sequence: prefix + 1, EntryID: "new", Kind: "message", PayloadJSON: []byte(`{"text":"new"}`), Revision: 2}
	if err := store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "append", Workspace: "/workspace", ExpectedRevision: 1, Revision: 2, Entries: []db.TranscriptEntry{added}}); err != nil {
		t.Fatal(err)
	}
	var attempts int
	if err := store.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM node_insert_attempts`).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 {
		t.Fatalf("history node insert attempts = %d, want 1", attempts)
	}
	var newHead string
	if err := store.DB().QueryRowContext(t.Context(), `SELECT head FROM session_history_heads WHERE session_id = 'append' AND kind = 'transcript'`).Scan(&newHead); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		head  string
		count int
	}{{oldHead, prefix}, {newHead, prefix + 1}} {
		got, _, _, err := store.ReadCheckpointHistory(t.Context(), db.CheckpointHistory{TranscriptHead: tc.head, StateID: stateID})
		if err != nil || len(got) != tc.count {
			t.Fatalf("history %q: entries = %d, error = %v, want %d", tc.head, len(got), err, tc.count)
		}
		if got[0].EntryID != "e1" || got[prefix-1].EntryID != entries[prefix-1].EntryID {
			t.Fatalf("history %q changed prefix: %#v", tc.head, got)
		}
	}
}

func TestTranscriptHistoryEditedPrefixRebuilds(t *testing.T) {
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	original := db.TranscriptEntry{Sequence: 1, EntryID: "first", Kind: "message", PayloadJSON: []byte(`{"text":"old"}`), Revision: 1}
	if err := store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "edit", Workspace: "/workspace", Revision: 1, Entries: []db.TranscriptEntry{original}}); err != nil {
		t.Fatal(err)
	}
	var oldHead, stateID string
	if err := store.DB().QueryRowContext(t.Context(), `SELECT head FROM session_history_heads WHERE session_id = 'edit' AND kind = 'transcript'`).Scan(&oldHead); err != nil {
		t.Fatal(err)
	}
	if err := store.DB().QueryRowContext(t.Context(), `SELECT id FROM session_history_values LIMIT 1`).Scan(&stateID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().ExecContext(t.Context(), `CREATE TABLE node_insert_attempts (id TEXT); CREATE TRIGGER count_nodes BEFORE INSERT ON session_history_nodes BEGIN INSERT INTO node_insert_attempts VALUES (NEW.id); END;`); err != nil {
		t.Fatal(err)
	}
	changed := original
	changed.PayloadJSON = []byte(`{"text":"edited"}`)
	changed.Revision = 2
	if err := store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "edit", Workspace: "/workspace", ExpectedRevision: 1, Revision: 2, Entries: []db.TranscriptEntry{changed}}); err != nil {
		t.Fatal(err)
	}
	var attempts int
	if err := store.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM node_insert_attempts`).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 {
		t.Fatalf("edited prefix insert attempts = %d, want 1", attempts)
	}
	var newHead string
	if err := store.DB().QueryRowContext(t.Context(), `SELECT head FROM session_history_heads WHERE session_id = 'edit' AND kind = 'transcript'`).Scan(&newHead); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ head, payload string }{{oldHead, `{"text":"old"}`}, {newHead, `{"text":"edited"}`}} {
		got, _, _, err := store.ReadCheckpointHistory(t.Context(), db.CheckpointHistory{TranscriptHead: tc.head, StateID: stateID})
		if err != nil || len(got) != 1 {
			t.Fatalf("history %q: entries = %#v, error = %v", tc.head, got, err)
		}
		if string(got[0].PayloadJSON) != tc.payload {
			t.Fatalf("history %q payload = %s, want %s", tc.head, got[0].PayloadJSON, tc.payload)
		}
	}
}

func TestTranscriptHistoryAppendRejectsCorruptHistoricalValue(t *testing.T) {
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	entries := []db.TranscriptEntry{
		{Sequence: 1, EntryID: "first", Kind: "message", PayloadJSON: []byte(`{"text":"first"}`), Revision: 1},
		{Sequence: 2, EntryID: "second", Kind: "message", PayloadJSON: []byte(`{"text":"second"}`), Revision: 1},
	}
	if err := store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "corrupt", Workspace: "/workspace", Revision: 1, Entries: entries}); err != nil {
		t.Fatal(err)
	}
	// Break the oldest value: verifying only the current head would miss it.
	if _, err := store.DB().ExecContext(t.Context(), `DROP TRIGGER session_history_values_immutable;
UPDATE session_history_values SET payload = x'00' WHERE id = (
  SELECT value_id FROM session_history_nodes WHERE parent_id = ''
);`); err != nil {
		t.Fatal(err)
	}
	added := db.TranscriptEntry{Sequence: 3, EntryID: "third", Kind: "message", PayloadJSON: []byte(`{"text":"third"}`), Revision: 2}
	err = store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "corrupt", Workspace: "/workspace", ExpectedRevision: 1, Revision: 2, Entries: []db.TranscriptEntry{added}})
	if !errors.Is(err, db.ErrCheckpointCorrupt) {
		t.Fatalf("append with corrupt historical value: %v, want ErrCheckpointCorrupt", err)
	}
	transcript, err := store.GetSessionTranscript(t.Context(), "corrupt")
	if err != nil || transcript.Revision != 1 {
		t.Fatalf("rolled-back transcript: revision %d, error %v", transcript.Revision, err)
	}
}

func TestTranscriptHistoryAppendMissingPrefixNodeDoesNotMaskCorruption(t *testing.T) {
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	entries := []db.TranscriptEntry{
		{Sequence: 1, EntryID: "first", Kind: "message", PayloadJSON: []byte(`{"text":"first"}`), Revision: 1},
		{Sequence: 2, EntryID: "second", Kind: "message", PayloadJSON: []byte(`{"text":"second"}`), Revision: 1},
	}
	if err := store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "mixed", Workspace: "/workspace", Revision: 1, Entries: entries}); err != nil {
		t.Fatal(err)
	}
	var oldHead string
	if err := store.DB().QueryRowContext(t.Context(), `SELECT head FROM session_history_heads WHERE session_id = 'mixed' AND kind = 'transcript'`).Scan(&oldHead); err != nil {
		t.Fatal(err)
	}
	// A missing oldest node permits rebuild, but must not hide a corrupt later value.
	if _, err := store.DB().ExecContext(t.Context(), `DELETE FROM session_history_nodes WHERE parent_id = '';
DROP TRIGGER session_history_values_immutable;
UPDATE session_history_values SET payload = x'00' WHERE id = (
  SELECT value_id FROM session_history_nodes WHERE id = ?
);`, oldHead); err != nil {
		t.Fatal(err)
	}
	added := db.TranscriptEntry{Sequence: 3, EntryID: "third", Kind: "message", PayloadJSON: []byte(`{"text":"third"}`), Revision: 2}
	err = store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "mixed", Workspace: "/workspace", ExpectedRevision: 1, Revision: 2, Entries: []db.TranscriptEntry{added}})
	if !errors.Is(err, db.ErrCheckpointCorrupt) {
		t.Fatalf("append with missing node and corrupt value: %v, want ErrCheckpointCorrupt", err)
	}
	transcript, err := store.GetSessionTranscript(t.Context(), "mixed")
	if err != nil || transcript.Revision != 1 || len(transcript.Entries) != 2 {
		t.Fatalf("rolled-back transcript: revision %d, entries %d, error %v", transcript.Revision, len(transcript.Entries), err)
	}
	var head string
	if err := store.DB().QueryRowContext(t.Context(), `SELECT head FROM session_history_heads WHERE session_id = 'mixed' AND kind = 'transcript'`).Scan(&head); err != nil || head != oldHead {
		t.Fatalf("rolled-back head: %q, error %v, want %q", head, err, oldHead)
	}
}
