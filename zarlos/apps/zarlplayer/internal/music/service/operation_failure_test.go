package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func TestRetrievalBudgetBackoffAndExpiry(t *testing.T) {
	flights, store, _ := newOperationFlights(t)
	key := "a|lyrics|budget-test"
	calls := 0
	run := func(ctx context.Context) error { calls++; <-ctx.Done(); return ctx.Err() }
	lease, err := flights.AcquireOperation(t.Context(), key, operations.Policy{Budget: 5 * time.Millisecond}, false, run)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if err := lease.Wait(t.Context()); !errors.Is(err, operations.ErrBudgetExceeded) {
		t.Fatalf("budget: %v", err)
	}
	_, err = flights.AcquireOperation(t.Context(), key, operations.Policy{}, false, run)
	var timeout *service.RetrievalTimeoutError
	if !errors.As(err, &timeout) || timeout.RetryAt.Before(time.Now()) || calls != 1 {
		t.Fatalf("cached deadline: %v calls %d", err, calls)
	}
	if err := store.ClearOperationFailure(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	if err := store.PutOperationFailure(t.Context(), key, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	next, err := flights.AcquireOperation(t.Context(), key, operations.Policy{}, false, func(context.Context) error { calls++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer next.Release()
	if err := next.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls: %d", calls)
	}
	if _, found, err := store.OperationFailure(t.Context(), key); err != nil || found {
		t.Fatalf("success did not clear: %v %v", found, err)
	}
}

func TestRetrievalCallerCancellationDoesNotBackoff(t *testing.T) {
	flights, store, _ := newOperationFlights(t)
	ctx, cancel := context.WithCancel(t.Context())
	lease, err := flights.AcquireOperation(ctx, "a|track|cancel-test", operations.Policy{Budget: time.Second}, false, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	lease.Release()
	<-lease.Done()
	if _, found, err := store.OperationFailure(t.Context(), "a|track|cancel-test"); err != nil || found {
		t.Fatalf("caller cancellation persisted: %v %v", found, err)
	}
}
