package db_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestSettlementWriterQueue(t *testing.T) {
	f := newVersionedAccountingFixture(t, "completed-delta")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const key = "queued-probe"
	if err := f.store.SetSetting(ctx, f.record.Workspace, key, "before"); err != nil {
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

	pool := f.store.DB()
	settleCtx, stopSettlement := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() {
		stopSettlement()
		cancel()
		_ = lock.Rollback()
		workers.Wait()
	}()
	type result struct {
		receipt db.SessionContentVersion
		err     error
	}
	settled := make(chan result, 1)
	workers.Go(func() {
		receipt, err := f.store.CommitCompletedTurnWithAccountingBatchVersioned(settleCtx, f.record, f.update, f.expected, db.SessionAccountingBatch{})
		settled <- result{receipt, err}
	})
	waitForQueueState(t, ctx, func() bool { return pool.Stats().InUse == 1 })

	// A queued writer can cancel independently without taking over the pool
	// connection or changing the setting.
	before := pool.Stats().WaitCount
	shortCtx, stopShort := context.WithCancel(ctx)
	defer stopShort()
	short := make(chan error, 1)
	workers.Go(func() { short <- f.store.SetSetting(shortCtx, f.record.Workspace, key, "cancelled") })
	waitForQueueState(t, ctx, func() bool { return pool.Stats().WaitCount > before })
	stopShort()
	select {
	case err := <-short:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled queued writer: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("cancelled writer did not leave the queue")
	}

	previousWaits := pool.Stats().WaitCount
	queued := make(chan error, 1)
	workers.Go(func() { queued <- f.store.SetSetting(ctx, f.record.Workspace, key, "after") })
	waitForQueueState(t, ctx, func() bool { return pool.Stats().WaitCount > previousWaits })
	if value, err := f.store.GetSetting(ctx, f.record.Workspace, key); err != nil || value != "before" {
		t.Fatalf("reader did not observe committed value while writers waited: %q, %v", value, err)
	}

	// The settlement must yield even though the external writer still holds
	// the SQLite lock. The surviving writer can proceed after lock release.
	stopSettlement()
	select {
	case save := <-settled:
		if !errors.Is(save.err, context.Canceled) || save.receipt != (db.SessionContentVersion{}) {
			t.Fatalf("cancelled settlement: %v, receipt present=%t", save.err, save.receipt != (db.SessionContentVersion{}))
		}
	case <-ctx.Done():
		t.Fatal("settlement did not yield with the external lock still held")
	}
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-queued:
		if err != nil {
			t.Fatalf("queued writer after lock release: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("queued writer did not complete after lock release")
	}
	if value, err := f.store.GetSetting(ctx, f.record.Workspace, key); err != nil || value != "after" {
		t.Fatalf("queued writer did not persist: %q, %v", value, err)
	}
	if version, err := f.store.SessionVersion(ctx, f.record.ID); err != nil || version != f.expected {
		t.Fatalf("cancelled settlement changed the durable version: %v", err)
	}
}

func waitForQueueState(t *testing.T, ctx context.Context, ready func() bool) {
	t.Helper()
	// database/sql does not expose a queue notification. Poll its public
	// stats for the observed state, without a fixed scheduling delay.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatal("writer pool did not reach the expected state")
		case <-ticker.C:
		}
	}
}
