package db_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/db"
)

func seedTranscriptPrefix(t testing.TB, count int) *db.Store {
	t.Helper()
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	entries := make([]db.TranscriptEntry, count)
	for i := range entries {
		entries[i] = db.TranscriptEntry{Sequence: uint64(i + 1), EntryID: fmt.Sprintf("e%d", i+1), Kind: "message", PayloadJSON: []byte(`{"text":"prefix"}`), Revision: 1}
	}
	entries[count-1].PayloadJSON = fmt.Appendf(nil, `{"text":"%s"}`, strings.Repeat("x", 16384))
	if err := store.UpdateActiveTranscript(t.Context(), db.TranscriptUpdate{SessionID: "pages", Workspace: "/workspace", Revision: 1, Entries: entries}); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestTranscriptHistoryAppendAcrossPages(t *testing.T) {
	const headQuery = `SELECT head FROM session_history_heads WHERE session_id = 'pages' AND kind = 'transcript'`
	const damageValue = `UPDATE session_history_values SET payload = zeroblob(length(payload)) WHERE id = (SELECT value_id FROM session_history_nodes WHERE id = ?)`
	for _, tc := range []struct {
		name, damage string
		wantValues   int
		wantErr      error
	}{
		{"missing node only", `SELECT ?`, 1, nil},
		{"missing large value", `DELETE FROM session_history_values WHERE id = (SELECT value_id FROM session_history_nodes WHERE id = ?)`, 2, nil},
		{"wrong parent", `UPDATE session_history_nodes SET parent_id = id WHERE id = ?`, 0, db.ErrCheckpointCorrupt},
		{"wrong value link", `UPDATE session_history_nodes SET value_id = (SELECT value_id FROM session_history_nodes ORDER BY rowid LIMIT 1) WHERE id = ?`, 0, db.ErrCheckpointCorrupt},
		{"same length large payload", damageValue, 0, db.ErrCheckpointCorrupt},
		{"damaged orphan", damageValue + `; DELETE FROM session_history_nodes WHERE id = ?1`, 0, db.ErrCheckpointCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const count = 260
			ctx := t.Context()
			store := seedTranscriptPrefix(t, count)
			version, err := store.SessionVersion(ctx, "pages")
			if err != nil {
				t.Fatal(err)
			}
			raw := store.DB()
			var oldHead string
			if err := raw.QueryRowContext(ctx, headQuery).Scan(&oldHead); err != nil {
				t.Fatal(err)
			}
			// A repair on page one must roll back if page three is damaged.
			if _, err := raw.ExecContext(ctx, `DROP TRIGGER session_history_values_immutable;
				DROP TRIGGER session_history_nodes_immutable; PRAGMA foreign_keys=OFF;
				DELETE FROM session_history_nodes WHERE parent_id = '';`); err != nil {
				t.Fatal(err)
			}
			if _, err := raw.ExecContext(ctx, tc.damage, oldHead); err != nil {
				t.Fatal(err)
			}
			if _, err := raw.ExecContext(ctx, `PRAGMA foreign_keys=ON;
				CREATE TABLE attempts (kind TEXT);
				CREATE TRIGGER nodes BEFORE INSERT ON session_history_nodes BEGIN INSERT INTO attempts VALUES ('node'); END;
				CREATE TRIGGER vals BEFORE INSERT ON session_history_values BEGIN INSERT INTO attempts VALUES ('value'); END;`); err != nil {
				t.Fatal(err)
			}
			added := db.TranscriptEntry{Sequence: count + 1, EntryID: "new", Kind: "message", PayloadJSON: []byte(`{}`), Revision: 2}
			update := db.TranscriptUpdate{SessionID: "pages", Workspace: "/workspace", Label: "new label", ExpectedRevision: 1, Revision: 2, Entries: []db.TranscriptEntry{added}}
			_, err = store.UpdateActiveTranscriptVersioned(ctx, update, version)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("append: %v, want %v", err, tc.wantErr)
			}
			var head string
			if err := raw.QueryRowContext(ctx, headQuery).Scan(&head); err != nil {
				t.Fatal(err)
			}
			if tc.wantErr == nil {
				var nodes, values int
				if err := raw.QueryRowContext(ctx, `SELECT sum(kind='node'), sum(kind='value') FROM attempts`).Scan(&nodes, &values); err != nil {
					t.Fatal(err)
				}
				if nodes != 2 || values != tc.wantValues {
					t.Fatalf("node/value attempts = %d/%d, want 2/%d", nodes, values, tc.wantValues)
				}
				var stateID string
				if err := raw.QueryRowContext(ctx, `SELECT value_id FROM session_history_nodes WHERE id = ?`, head).Scan(&stateID); err != nil {
					t.Fatal(err)
				}
				got, _, _, err := store.ReadCheckpointHistory(ctx, db.CheckpointHistory{TranscriptHead: head, StateID: stateID})
				if err != nil || len(got) != count+1 || got[count].EntryID != added.EntryID {
					t.Fatalf("repaired history: %d entries, err=%v", len(got), err)
				}
				return
			}
			var roots int
			if err := raw.QueryRowContext(ctx, `SELECT count(*) FROM session_history_nodes WHERE parent_id = ''`).Scan(&roots); err != nil {
				t.Fatal(err)
			}
			if head != oldHead || roots != 0 {
				t.Fatalf("history escaped rollback: head changed=%t, roots=%d", head != oldHead, roots)
			}
			if got, err := store.SessionVersion(ctx, "pages"); err != nil || got != version {
				t.Fatalf("session version not preserved: %v", err)
			}
			if got, err := store.GetSessionTranscript(ctx, "pages"); err != nil || got.Revision != 1 || len(got.Entries) != count {
				t.Fatalf("rolled-back revision=%d, entries=%d, err=%v", got.Revision, len(got.Entries), err)
			}
		})
	}
}

// Write one fresh tail link per iteration while keeping the prefix length fixed.
func BenchmarkTranscriptHistoryTail(b *testing.B) {
	for _, count := range []int{80, 260} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			store := seedTranscriptPrefix(b, count)
			update := db.TranscriptUpdate{SessionID: "pages", Workspace: "/workspace", Revision: 1, Entries: []db.TranscriptEntry{{Sequence: uint64(count + 1), EntryID: "tail", Kind: "message", PayloadJSON: []byte(`{}`)}}}
			b.ReportAllocs()
			for b.Loop() {
				update.ExpectedRevision = update.Revision
				update.Revision++
				update.Entries[0].Revision = update.Revision
				if err := store.UpdateActiveTranscript(b.Context(), update); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
