package db_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestBeforeVerifiedReplay(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		raw, reopen, appendSuffix bool
		damage                    string
		want                      error
	}{
		{name: "same head"},
		{name: "one new message", appendSuffix: true},
		{name: "restart checks again", reopen: true},
		{name: "other writer corrupts same length", damage: `UPDATE session_history_values SET payload = zeroblob(length(payload)) WHERE length(payload) > 8192`, want: db.ErrCheckpointCorrupt},
		{name: "raw pool corrupts prefix before append", raw: true, appendSuffix: true, damage: `UPDATE session_history_values SET payload = zeroblob(length(payload)) WHERE length(payload) > 8192`, want: db.ErrCheckpointCorrupt},
		{name: "other writer removes value before append", appendSuffix: true, damage: `DELETE FROM session_history_values WHERE length(payload) > 8192`, want: db.ErrCheckpointUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "history.db")
			open := func() *db.Store {
				store, err := db.Open(ctx, path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = store.Close() })
				return store
			}
			store := open()
			record := db.SessionRecord{ID: "source", Workspace: t.TempDir(), ContextJSON: []byte(`[]`)}
			update := db.TranscriptUpdate{SessionID: record.ID, Workspace: record.Workspace}
			boundary := preparedHistoryBoundary(db.SessionCheckpoint{SessionID: record.ID, SourceSessionID: record.ID, Workspace: record.Workspace, FormatVersion: 2, BoundaryID: "prompt"}, nil)
			var version db.SessionContentVersion
			commit := func(id string) (db.CheckpointStats, error) {
				boundary.Checkpoint.ID = id
				boundary.Progress = new(db.CheckpointProgress)
				next, err := store.CommitBeforeTurnVersioned(ctx, record, update, boundary, record.ID, version)
				if err == nil {
					version = next
				} else if next != (db.SessionContentVersion{}) {
					t.Fatal("failed publication returned a receipt")
				}
				return boundary.Progress.Snapshot(), err
			}
			if _, err := commit("seed"); err != nil {
				t.Fatal(err)
			}
			messages := make([][]byte, 257)
			messages[0] = []byte(`"` + strings.Repeat("z", 65536) + `"`)
			for i := 1; i < len(messages); i++ {
				messages[i] = fmt.Appendf(nil, `{"n":%d}`, i)
			}
			if err := store.AppendSessionReplay(ctx, record.ID, messages); err != nil {
				t.Fatal(err)
			}
			cold, err := commit("cold")
			if err != nil || cold.ReusedPrefix || cold.ReplayLinks != 257 || cold.ReplayBytes < 65536 {
				t.Fatalf("cold: %+v %v", cold, err)
			}
			if tc.reopen {
				if err := store.Close(); err != nil {
					t.Fatal(err)
				}
				store = open()
			}
			if tc.damage != "" {
				writer := store
				if !tc.raw {
					writer = open()
				}
				if _, err := writer.DB().ExecContext(ctx, `DROP TRIGGER session_history_values_immutable; PRAGMA foreign_keys=OFF;`+tc.damage); err != nil {
					t.Fatal(err)
				}
			}
			if tc.appendSuffix {
				if err := store.AppendSessionReplay(ctx, record.ID, [][]byte{[]byte(`"new"`)}); err != nil {
					t.Fatal(err)
				}
			}
			// A duplicate checkpoint cannot publish the newly observed suffix.
			if _, err := commit("cold"); !errors.Is(err, db.ErrCheckpointConflict) {
				t.Fatalf("duplicate: %v", err)
			}
			stats, err := commit("next")
			if !errors.Is(err, tc.want) {
				t.Fatalf("next: %+v, %v, want %v", stats, err, tc.want)
			}
			if tc.want != nil {
				if got, err := store.SessionVersion(ctx, record.ID); err != nil || got != version {
					t.Fatalf("row changed: %v", err)
				}
				if _, err := store.GetSessionCheckpoint(ctx, record.ID, "next"); !errors.Is(err, db.ErrCheckpointUnavailable) {
					t.Fatalf("published damaged prefix: %v", err)
				}
				if result, err := store.GarbageCollectHistory(ctx); !errors.Is(err, tc.want) || result != (db.HistoryGCResult{}) {
					t.Fatalf("GC result=%+v err=%v", result, err)
				}
				return
			}
			var links int64
			if tc.reopen {
				links = 257
			} else if tc.appendSuffix {
				links = 1
			}
			if stats.ReusedPrefix == tc.reopen || stats.ReplayLinks != links {
				t.Fatalf("next: %+v expected %d new links", stats, links)
			}
		})
	}
}

// Install the trigger through a separate writer before verification. A change
// during checkpoint publication must invalidate even an already matched prefix.
func TestBeforeReplayInvalidatedDuringPublication(t *testing.T) {
	for _, table := range []string{"session_checkpoints", "session_checkpoint_history"} {
		t.Run(table, func(t *testing.T) {
			ctx := t.Context()
			f := newVersionedAccountingFixture(t, "before-initial")
			other, err := db.Open(ctx, f.path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = other.Close() })
			if _, err := other.DB().ExecContext(ctx, `CREATE TRIGGER break_prefix AFTER INSERT ON `+table+`
				WHEN NEW.checkpoint_id = 'damaged' BEGIN DELETE FROM session_history_nodes; END`); err != nil {
				t.Fatal(err)
			}
			batch := db.SessionHistoryBatch{ID: "seed", Messages: [][]byte{[]byte(`"message"`)}}
			version, err := f.store.CommitBeforeTurnVersioned(ctx, f.record, f.update, f.boundary, "", f.expected, batch)
			if err != nil {
				t.Fatal(err)
			}
			f.boundary.Checkpoint.ID = "damaged"
			got, err := f.store.CommitBeforeTurnVersioned(ctx, f.record, f.update, f.boundary, "", version)
			if !errors.Is(err, db.ErrCheckpointCorrupt) || got != (db.SessionContentVersion{}) {
				t.Fatalf("damaged checkpoint escaped rollback: %v", err)
			}
			f.boundary.Checkpoint.ID = "retry"
			f.boundary.Progress = new(db.CheckpointProgress)
			if _, err := f.store.CommitBeforeTurnVersioned(ctx, f.record, f.update, f.boundary, "", version); err != nil {
				t.Fatal(err)
			}
			if stats := f.boundary.Progress.Snapshot(); stats.ReusedPrefix || stats.ReplayLinks != 1 {
				t.Fatalf("stale verification after rollback: %+v", stats)
			}
		})
	}
}

func TestBeforeWriterWaitLimit(t *testing.T) {
	f := newVersionedAccountingFixture(t, "before-delta")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := f.store.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	f.boundary.WriterWaitLimit = 50 * time.Millisecond
	f.boundary.Progress = new(db.CheckpointProgress)
	got, err := f.store.CommitBeforeTurnVersioned(ctx, f.record, f.update, f.boundary, f.record.ID, f.expected)
	if !errors.Is(err, db.ErrSessionWriterWait) || !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || got != (db.SessionContentVersion{}) {
		t.Fatalf("parent=%v save=%v", ctx.Err(), err)
	}
	if stats := f.boundary.Progress.Snapshot(); stats.WaitingForWriter || stats.WriterWait <= 0 || stats.ReplayLinks != 0 {
		t.Fatalf("writer progress: %+v", stats)
	}
}

func TestBeforeClosedStoreReturnsTypedStorageError(t *testing.T) {
	f := newVersionedAccountingFixture(t, "closed")
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}

	_, err := f.store.CommitBeforeTurnVersioned(t.Context(), f.record, f.update, f.boundary, f.record.ID, f.expected)
	if !errors.Is(err, db.ErrSessionStorageUnavailable) {
		t.Fatalf("error = %v, want ErrSessionStorageUnavailable", err)
	}
}
