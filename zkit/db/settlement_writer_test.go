package db_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestSettlementWriterDeadline(t *testing.T) {
	const budget = 2 * time.Second
	for _, tc := range []struct {
		name string
		mode string
		hold time.Duration
		want error
	}{
		{name: "release before deadline", mode: "completed-delta", hold: 150 * time.Millisecond},
		{name: "deadline while writer still holds lock", mode: "checkpoint-delta", hold: 4 * time.Second, want: context.DeadlineExceeded},
		{name: "stale source after wait", mode: "completed-delta", hold: 150 * time.Millisecond, want: db.ErrCheckpointConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newVersionedAccountingFixture(t, tc.mode)
			ctx := t.Context()
			if errors.Is(tc.want, db.ErrCheckpointConflict) {
				if err := f.store.RenameSession(ctx, f.record.ID, "newer version"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := f.store.GetSessionResumeState(ctx, f.record.ID)
			if err != nil {
				t.Fatal(err)
			}
			var defaultTimeout int
			if err := f.store.DB().QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&defaultTimeout); err != nil {
				t.Fatal(err)
			}
			const originalTimeout = 23007
			if _, err := f.store.DB().ExecContext(ctx, "PRAGMA busy_timeout = 23007"); err != nil {
				t.Fatal(err)
			}
			// A TEMP table identifies the physical connection, not the Store.
			if _, err := f.store.DB().ExecContext(ctx, "CREATE TEMP TABLE settlement_writer_marker (id INTEGER)"); err != nil {
				t.Fatal(err)
			}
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
			entry := accountingEnvelope("writer-deadline")
			batch := db.SessionAccountingBatch{Roots: []db.SessionProviderAccounting{entry}}
			history := versionedAccountingBatch(entry.RequestBatchID)
			commit := func() (db.SessionContentVersion, error) {
				saveCtx, cancel := context.WithTimeout(ctx, budget)
				defer cancel()
				if tc.mode == "checkpoint-delta" {
					return f.store.CommitCheckpointTurnWithAccountingBatchVersioned(saveCtx, f.record, f.update, f.expected, batch, history)
				}
				return f.store.CommitCompletedTurnWithAccountingBatchVersioned(saveCtx, f.record, f.update, f.expected, batch, history)
			}

			// Release the real SQLite lock on a schedule, with a finite fallback
			// even if a regression makes the save outlive its deadline.
			released := make(chan error, 1)
			start := time.Now()
			timer := time.AfterFunc(tc.hold, func() { released <- lock.Rollback() })
			receipt, saveErr := commit()
			elapsed := time.Since(start)
			lockStillHeld := timer.Stop()
			if lockStillHeld {
				err = lock.Rollback()
			} else {
				err = <-released
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("save returned after %s, external lock still held=%t: %v", elapsed.Round(time.Millisecond), lockStillHeld, saveErr)
			if deadline := errors.Is(tc.want, context.DeadlineExceeded); lockStillHeld != deadline || deadline && elapsed > budget+time.Second {
				t.Fatalf("save returned at the wrong point relative to writer release: %s, lock held=%t", elapsed, lockStillHeld)
			}
			var reused bool
			if err := f.store.DB().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_temp_master WHERE name = 'settlement_writer_marker')").Scan(&reused); err != nil {
				t.Fatal(err)
			}
			wantTimeout := originalTimeout
			if !reused {
				if !errors.Is(tc.want, context.DeadlineExceeded) {
					t.Fatal("writer connection replaced without cancellation")
				}
				// Cancellation may race rollback. A discarded connection's
				// successor must have the Store's normal busy policy.
				wantTimeout = defaultTimeout
			}
			var restored int
			if err := f.store.DB().QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&restored); err != nil || restored != wantTimeout {
				t.Fatalf("writer reused=%t, timeout=%d, error=%v; want timeout %d", reused, restored, err, wantTimeout)
			}
			if !errors.Is(saveErr, tc.want) {
				t.Fatalf("save error = %v; want %v", saveErr, tc.want)
			}
			if tc.want != nil {
				if receipt != (db.SessionContentVersion{}) {
					t.Fatal("blocked or stale settlement returned a receipt")
				}
				after, err := f.store.GetSessionResumeState(ctx, f.record.ID)
				if err != nil || !reflect.DeepEqual(after, before) {
					t.Fatalf("blocked or stale settlement changed durable state: %v", err)
				}
				if _, err := f.store.GetSessionProviderAccounting(ctx, f.record.ID, entry.RequestBatchID); !errors.Is(err, db.ErrNotFound) {
					t.Fatalf("blocked or stale settlement persisted accounting: %v", err)
				}
				if errors.Is(tc.want, db.ErrCheckpointConflict) {
					return
				}
				receipt, saveErr = commit()
			}
			if saveErr != nil || receipt == (db.SessionContentVersion{}) || receipt == before.ContentVersion {
				t.Fatalf("save did not return a new receipt: %v", saveErr)
			}
			after, err := f.store.GetSessionResumeState(ctx, f.record.ID)
			if err != nil || after.ContentVersion != receipt || after.Transcript == nil || after.Transcript.Revision != f.update.Revision || !bytes.Equal(after.Session.ContextJSON, f.record.ContextJSON) {
				t.Fatalf("receipt does not match durable state: %v", err)
			}
			if _, err := f.store.GetSessionProviderAccounting(ctx, f.record.ID, entry.RequestBatchID); err != nil {
				t.Fatalf("successful settlement missing accounting: %v", err)
			}
		})
	}
}
