package operations_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func waitDone(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for completion")
	}
}

func TestBudgetAndErrorClassification(t *testing.T) {
	m := operations.New(t.Context(), 2)
	defer m.Close()
	if errors.Is(operations.ErrBudgetExceeded, context.DeadlineExceeded) || errors.Is(operations.ErrQueueFull, context.DeadlineExceeded) || errors.Is(operations.ErrClosed, context.DeadlineExceeded) {
		t.Fatal("owner errors must not masquerade as context deadline")
	}
	l, err := m.Acquire(t.Context(), "budget", operations.Policy{Budget: 10 * time.Millisecond}, false, func(ctx context.Context) error {
		<-ctx.Done()
		if !errors.Is(context.Cause(ctx), operations.ErrBudgetExceeded) {
			t.Errorf("worker cause = %v", context.Cause(ctx))
		}
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if err := l.Wait(t.Context()); !errors.Is(err, operations.ErrBudgetExceeded) || !errors.Is(l.Err(), operations.ErrBudgetExceeded) {
		t.Fatalf("budget errors: wait=%v lease=%v", err, l.Err())
	}
	l2, err := m.Acquire(t.Context(), "nil", operations.Policy{Budget: 10 * time.Millisecond}, false, func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Release()
	if err := l2.Wait(t.Context()); !errors.Is(err, operations.ErrBudgetExceeded) {
		t.Fatalf("nil after budget: %v", err)
	}
	providerErr := errors.New("provider 429")
	l3, err := m.Acquire(t.Context(), "provider", operations.Policy{Budget: 10 * time.Millisecond}, false, func(ctx context.Context) error {
		<-ctx.Done()
		return providerErr
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l3.Release()
	if err := l3.Wait(t.Context()); !errors.Is(err, providerErr) {
		t.Fatalf("provider error lost: %v", err)
	}
}

func TestSharedWaitersAndCallerCancellation(t *testing.T) {
	m := operations.New(t.Context(), 1)
	defer m.Close()
	first, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	second, cancelSecond := context.WithCancel(t.Context())
	defer cancelSecond()
	started := make(chan struct{})
	l1, err := m.Acquire(first, "key", operations.Policy{}, false, func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l1.Release()
	waitDone(t, started)
	l2, err := m.Acquire(second, "key", operations.Policy{}, false, func(context.Context) error {
		t.Error("joiner must not run")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Release()
	cancelFirst()
	if err := l1.Wait(first); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller wait: %v", err)
	}
	if m.Active() != 1 {
		t.Fatal("first caller canceled shared work")
	}
	cancelSecond()
	// AfterFunc automatically releases the canceled caller even without a Wait.
	deadline := time.After(time.Second)
	for m.Active() != 0 {
		select {
		case <-deadline:
			t.Fatal("last caller did not detach job")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	waitDone(t, l2.Done())
	if !errors.Is(l2.Err(), context.Canceled) {
		t.Fatalf("revoked error: %v", l2.Err())
	}
}

func TestBackgroundRetentionAndCloseJoin(t *testing.T) {
	m := operations.New(t.Context(), 1)
	started := make(chan struct{})
	finish := make(chan struct{})
	l, err := m.Acquire(t.Context(), "retained", operations.Policy{}, false, func(ctx context.Context) error {
		close(started)
		select {
		case <-finish:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, started)
	l.Retain()
	l.Release()
	if m.Active() != 1 {
		t.Fatal("retained work detached")
	}
	close(finish)
	if err := l.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	blocked := make(chan struct{})
	l2, err := m.Acquire(t.Context(), "close", operations.Policy{}, true, func(ctx context.Context) error {
		close(blocked)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, blocked)
	l2.Release()
	m.Close()
	m.Close()
	if !errors.Is(l2.Err(), context.Canceled) || m.Active() != 0 {
		t.Fatalf("close: err=%v active=%d", l2.Err(), m.Active())
	}
	if _, err := m.Acquire(t.Context(), "later", operations.Policy{}, false, func(context.Context) error { return nil }); !errors.Is(err, operations.ErrClosed) {
		t.Fatalf("admission after close: %v", err)
	}
}

func TestCapacityAcrossKeys(t *testing.T) {
	m := operations.New(t.Context(), 64)
	defer m.Close()
	leases := make([]*operations.Lease, 0, 64)
	for i := range 64 {
		l, err := m.Acquire(t.Context(), fmt.Sprintf("kind/%d", i), operations.Policy{}, true, func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
		leases = append(leases, l)
	}
	if m.Active() != 64 {
		t.Fatalf("active = %d", m.Active())
	}
	if _, err := m.Acquire(t.Context(), "other-kind", operations.Policy{}, false, func(context.Context) error { return nil }); !errors.Is(err, operations.ErrQueueFull) {
		t.Fatalf("capacity error: %v", err)
	}
	l, err := m.Acquire(t.Context(), "kind/0", operations.Policy{}, false, func(context.Context) error { t.Error("joined run"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
	for _, lease := range leases {
		lease.Release()
	}
}

func TestReplacementAndChangePublication(t *testing.T) {
	m := operations.New(t.Context(), 2)
	defer m.Close()
	oldStarted := make(chan struct{})
	oldFinish := make(chan struct{})
	old, err := m.Acquire(t.Context(), "key", operations.Policy{}, false, func(ctx context.Context) error {
		close(oldStarted)
		<-ctx.Done()
		<-oldFinish // simulate a slow canceled provider
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, oldStarted)
	old.Release()
	newFinish := make(chan struct{})
	next, err := m.Acquire(t.Context(), "key", operations.Policy{}, false, func(context.Context) error {
		<-newFinish
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Release()
	updated := m.Updated("key")
	changes := m.Changes()
	close(oldFinish)
	waitDone(t, old.Done())
	waitDone(t, changes)
	if !errors.Is(old.Err(), context.Canceled) || m.Active() != 1 || m.Updated("key") != updated {
		t.Fatal("old worker removed replacement or published wrong result")
	}
	changes = m.Changes()
	close(newFinish)
	waitDone(t, updated)
	waitDone(t, changes)
	if err := next.Err(); err != nil {
		t.Fatal(err)
	}
	waitDone(t, m.Updated("key"))
}

// A revoked key is no longer joinable, but its slow worker still occupies a slot.
func TestDetachedWorkersRetainCapacityUntilExit(t *testing.T) {
	for _, revoke := range []struct {
		name string
		call func(*operations.Manager, *operations.Lease)
	}{
		{"release", func(_ *operations.Manager, l *operations.Lease) { l.Release() }},
		{"cancel", func(m *operations.Manager, _ *operations.Lease) { m.Cancel("key") }},
		{"cancel matching", func(m *operations.Manager, _ *operations.Lease) {
			m.CancelMatching(func(key string) bool { return key == "key" })
		}},
	} {
		t.Run(revoke.name, func(t *testing.T) {
			m := operations.New(t.Context(), 1)
			oldStarted := make(chan struct{})
			oldCanceled := make(chan struct{})
			oldFinish := make(chan struct{})
			old, err := m.Acquire(t.Context(), "key", operations.Policy{}, false, func(ctx context.Context) error {
				close(oldStarted)
				<-ctx.Done()
				close(oldCanceled)
				<-oldFinish
				return ctx.Err()
			})
			if err != nil {
				t.Fatal(err)
			}
			defer old.Release()
			// Release the blocked worker even on a test failure, before Close joins it.
			defer m.Close()
			var oldFinishOnce sync.Once
			finishOld := func() { oldFinishOnce.Do(func() { close(oldFinish) }) }
			defer finishOld()
			waitDone(t, oldStarted)
			revoke.call(m, old)
			waitDone(t, oldCanceled)
			if m.Active() != 1 || m.Waiters("key") != 0 {
				t.Fatalf("detached: active=%d waiters=%d", m.Active(), m.Waiters("key"))
			}
			waitDone(t, m.Updated("key"))
			called := false
			if _, err := m.Acquire(t.Context(), "key", operations.Policy{}, false, func(context.Context) error { called = true; return nil }); !errors.Is(err, operations.ErrQueueFull) || called {
				t.Fatalf("same key before old exit: err=%v called=%v", err, called)
			}
			if _, err := m.Acquire(t.Context(), "other", operations.Policy{}, false, func(context.Context) error { called = true; return nil }); !errors.Is(err, operations.ErrQueueFull) || called {
				t.Fatalf("other key before old exit: err=%v called=%v", err, called)
			}
			finishOld()
			waitDone(t, old.Done())
			if m.Active() != 0 {
				t.Fatalf("after exit: active=%d", m.Active())
			}
			newFinish := make(chan struct{})
			var newFinishOnce sync.Once
			finishNew := func() { newFinishOnce.Do(func() { close(newFinish) }) }
			defer finishNew()
			next, err := m.Acquire(t.Context(), "key", operations.Policy{}, false, func(context.Context) error { <-newFinish; return nil })
			if err != nil {
				t.Fatal(err)
			}
			defer next.Release()
			if m.Active() != 1 || m.Updated("key") != next.Done() {
				t.Fatal("replacement not admitted")
			}
			finishNew()
			waitDone(t, next.Done())
		})
	}
}

func TestAcquireCloseRace(t *testing.T) {
	testContext := t.Context()
	for range 20 {
		m := operations.New(testContext, 64)
		var wg sync.WaitGroup
		for i := range 64 {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				l, err := m.Acquire(testContext, fmt.Sprintf("k%d", i), operations.Policy{}, false, func(ctx context.Context) error {
					<-ctx.Done()
					return ctx.Err()
				})
				if err == nil {
					l.Release()
				} else if !errors.Is(err, operations.ErrClosed) && !errors.Is(err, operations.ErrQueueFull) {
					t.Errorf("unexpected admission error: %v", err)
				}
			}(i)
		}
		m.Close()
		wg.Wait()
		if m.Active() != 0 {
			t.Fatal("active keys remain after close")
		}
	}
}

func TestExplicitCancelAndValidation(t *testing.T) {
	m := operations.New(t.Context(), 1)
	defer m.Close()
	for _, tc := range []struct {
		key string
		run func(context.Context) error
	}{
		{"", func(context.Context) error { return nil }},
		{"key", nil},
	} {
		if _, err := m.Acquire(t.Context(), tc.key, operations.Policy{}, false, tc.run); err == nil {
			t.Fatal("invalid work admitted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Acquire(ctx, "key", operations.Policy{}, false, func(context.Context) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller admission: %v", err)
	}
	l, err := m.Acquire(t.Context(), "key", operations.Policy{}, true, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	m.Cancel("key")
	if err := l.Wait(t.Context()); !errors.Is(err, context.Canceled) || m.Active() != 0 {
		t.Fatalf("cancel: active=%d, err=%v", m.Active(), err)
	}
	m.Cancel("key")
	changes := m.Changes()
	m.Close()
	waitDone(t, changes)
}
