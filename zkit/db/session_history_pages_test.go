package db_test

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestHistoryAcrossPages(t *testing.T) {
	store, checkpoint := historyStore(t)
	ctx := t.Context()
	entries := make([]db.TranscriptEntry, 273)
	for i := range entries {
		entries[i] = db.TranscriptEntry{Sequence: uint64(i + 1), PayloadJSON: []byte(`{"text":"old"}`)}
	}
	// Force both the byte and link limits to be crossed during verification.
	entries[240].PayloadJSON = bytes.Repeat([]byte(" "), 1<<20)
	capture := func(rows []db.TranscriptEntry) db.CheckpointHistory {
		t.Helper()
		ref, err := store.CaptureSessionHistory(ctx, checkpoint.SessionID, rows, []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	first := capture(entries)
	if again := capture(entries); again.TranscriptHead != first.TranscriptHead {
		t.Fatal("repeated capture changed the immutable head")
	}
	changed := slices.Clone(entries)
	changed[129].PayloadJSON = []byte(`{"text":"new"}`)
	second := capture(changed)
	if second.TranscriptHead == first.TranscriptHead {
		t.Fatal("historical edit reused the old suffix")
	}
	if _, err := store.GarbageCollectHistory(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ref  db.CheckpointHistory
		want []db.TranscriptEntry
	}{{first, entries}, {second, changed}} {
		got, _, _, err := store.ReadCheckpointHistory(ctx, tc.ref)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("pinned history after GC: got %d entries, err=%v", len(got), err)
		}
	}
}

func TestHistoryRejectsBrokenPrefixAcrossPages(t *testing.T) {
	for _, tc := range []struct {
		name, damage string
		want         error
	}{
		{"missing node", `DELETE FROM session_history_nodes WHERE parent_id = ''`, db.ErrCheckpointUnavailable},
		{"missing value", `DELETE FROM session_history_values WHERE id IN (SELECT value_id FROM session_history_nodes WHERE parent_id = '')`, db.ErrCheckpointUnavailable},
		{"altered value", `UPDATE session_history_values SET payload = X'00' WHERE id IN (SELECT value_id FROM session_history_nodes WHERE parent_id = '')`, db.ErrCheckpointCorrupt},
		{"cycle", `UPDATE session_history_nodes SET parent_id = id WHERE parent_id = ''`, db.ErrCheckpointCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, checkpoint := historyStore(t)
			ctx := t.Context()
			entries := make([]db.TranscriptEntry, 260)
			for i := range entries {
				entries[i].Sequence = uint64(i + 1)
			}
			ref, err := store.CaptureSessionHistory(ctx, checkpoint.SessionID, entries, []byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			// Simulate a damaged file in this isolated test database, bypassing
			// the guards that normally prevent mutation of immutable records.
			if _, err := store.DB().ExecContext(ctx, `DROP TRIGGER session_history_values_immutable;
				DROP TRIGGER session_history_nodes_immutable; PRAGMA foreign_keys=OFF;`); err != nil {
				t.Fatal(err)
			}
			if _, err := store.DB().ExecContext(ctx, tc.damage); err != nil {
				t.Fatal(err)
			}
			checkpoint.ID, checkpoint.History = "damaged", ref
			if err := store.SaveSessionCheckpoint(ctx, checkpoint); !errors.Is(err, tc.want) {
				t.Fatalf("publication = %v, want %v", err, tc.want)
			}
			if _, err := store.GetSessionCheckpoint(ctx, checkpoint.SessionID, checkpoint.ID); !errors.Is(err, db.ErrCheckpointUnavailable) {
				t.Fatalf("checkpoint escaped rollback: %v", err)
			}
			if _, err := store.GarbageCollectHistory(ctx); !errors.Is(err, tc.want) {
				t.Fatalf("GC = %v, want %v", err, tc.want)
			}
		})
	}
}
