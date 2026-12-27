package db_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/db"
)

// Keep the visible transcript empty to measure the replay cost after compaction.
func BenchmarkBeforeReplay(b *testing.B) {
	for _, tc := range []struct{ links, size int }{{0, 0}, {129, 512}, {4096, 1024}, {1024, 65536}, {128, 1 << 20}, {640, 1 << 20}} {
		b.Run(fmt.Sprintf("%dx%d", tc.links, tc.size), func(b *testing.B) {
			ctx := b.Context()
			store, err := db.Open(ctx, b.TempDir()+"/state.db")
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = store.Close() })
			record := db.SessionRecord{ID: "source", Workspace: b.TempDir(), ContextJSON: []byte(`[]`), PendingJSON: []byte(`{"text":"test"}`)}
			update := db.TranscriptUpdate{SessionID: record.ID, Workspace: record.Workspace}
			boundary := preparedHistoryBoundary(db.SessionCheckpoint{ID: "seed", SessionID: record.ID, SourceSessionID: record.ID, Workspace: record.Workspace, FormatVersion: 2, BoundaryID: "prompt"}, nil)
			version, err := store.CommitBeforeTurnVersioned(ctx, record, update, boundary, "", db.SessionContentVersion{})
			if err != nil {
				b.Fatal(err)
			}
			payload := strings.Repeat("x", tc.size)
			for start := 0; start < tc.links; {
				n := min(tc.links-start, 64, (4<<20)/tc.size)
				messages := make([][]byte, n)
				for i := range messages {
					messages[i] = fmt.Appendf(nil, `{"id":%d,"body":"%s"}`, start+i, payload)
				}
				if err := store.AppendSessionReplay(ctx, record.ID, messages); err != nil {
					b.Fatal(err)
				}
				start += n
			}
			// Warm the verified head outside the timer. Full is deliberately
			// last: exposing the raw writer disables reuse for this Store.
			boundary.Checkpoint.ID = "prime"
			version, err = store.CommitBeforeTurnVersioned(ctx, record, update, boundary, record.ID, version)
			if err != nil {
				b.Fatal(err)
			}
			for _, mode := range []string{"unchanged", "append", "full"} {
				b.Run(mode, func(b *testing.B) {
					if mode == "full" {
						_ = store.DB()
					}
					var pages int64
					if err := store.ReadDB().QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
						b.Fatal(err)
					}
					b.ReportAllocs()
					var checked int64
					for i := 0; b.Loop(); i++ {
						boundary.Checkpoint.ID = mode + strconv.Itoa(i)
						boundary.Progress = new(db.CheckpointProgress)
						var history []db.SessionHistoryBatch
						if mode == "append" {
							history = []db.SessionHistoryBatch{{ID: boundary.Checkpoint.ID, Messages: [][]byte{fmt.Appendf(nil, `{"turn":%d}`, i)}}}
						}
						saveCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
						version, err = store.CommitBeforeTurnVersioned(saveCtx, record, update, boundary, record.ID, version, history...)
						cancel()
						if err != nil {
							b.Fatal(err)
						}
						checked += boundary.Progress.Snapshot().ReplayLinks
					}
					var final int64
					if err := store.ReadDB().QueryRowContext(ctx, "PRAGMA page_count").Scan(&final); err != nil {
						b.Fatal(err)
					}
					b.ReportMetric(float64(final-pages)/float64(b.N), "pages-added/op")
					b.ReportMetric(float64(checked)/float64(b.N), "verified-links/op")
				})
			}
		})
	}
}
func TestBeforeWriterHonorsDeadline(t *testing.T) {
	for _, operation := range []string{"before", "draft", "rename", "transcript"} {
		t.Run(operation, func(t *testing.T) { checkWriterDeadline(t, operation) })
	}
}

func checkWriterDeadline(t *testing.T, operation string) {
	t.Helper()
	f := newVersionedAccountingFixture(t, "before-delta")
	ctx := t.Context()
	other, err := db.Open(ctx, f.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	lock, err := other.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback() }()
	if _, err := lock.ExecContext(ctx, "UPDATE settings SET value = value WHERE 0"); err != nil {
		t.Fatal(err)
	}
	commit := func(ctx context.Context) (db.SessionContentVersion, error) {
		switch operation {
		case "draft":
			return f.store.SaveSessionDraftVersioned(ctx, f.record, f.expected)
		case "rename":
			return f.store.RenameSessionVersioned(ctx, f.record.ID, "renamed", f.expected)
		case "transcript":
			return f.store.UpdateActiveTranscriptVersioned(ctx, f.update, f.expected)
		default:
			return f.store.CommitBeforeTurnVersioned(ctx, f.record, f.update, f.boundary, f.record.ID, f.expected)
		}
	}
	// Bound the external lock even when the driver ignores cancellation.
	released := make(chan error, 1)
	timer := time.AfterFunc(time.Second, func() { released <- lock.Rollback() })
	saveCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	version, saveErr := commit(saveCtx)
	cancel()
	stillHeld := timer.Stop()
	if stillHeld {
		err = lock.Rollback()
	} else {
		err = <-released
	}
	if err != nil {
		t.Fatal(err)
	}
	if !stillHeld || !errors.Is(saveErr, context.DeadlineExceeded) || version != (db.SessionContentVersion{}) {
		t.Fatalf("lock still held=%t, receipt=%t, err=%v", stillHeld, version != (db.SessionContentVersion{}), saveErr)
	}
	if _, err := commit(ctx); err != nil {
		t.Fatalf("guarded retry after releasing writer: %v", err)
	}
}
