package library_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func TestOperationBudgetBackoff(t *testing.T) {
	s := testStore(t)
	var calls atomic.Int32
	c := library.NewCoordinator(s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		calls.Add(1)
		<-ctx.Done()
		return music.Playlist{}, ctx.Err()
	}), "a")
	defer c.Close()
	_, err := c.Open(t.Context(), "id", false)
	if !errors.Is(err, operations.ErrBudgetExceeded) {
		t.Fatalf("budget error: %v", err)
	}
	retry, failure := c.Failure("id")
	if !errors.Is(failure, operations.ErrBudgetExceeded) || !retry.After(time.Now()) {
		t.Fatalf("budget failure/cooldown: %v %v", failure, retry)
	}
	_, err = c.Open(t.Context(), "id", false)
	if !errors.Is(err, operations.ErrBudgetExceeded) || calls.Load() != 1 {
		t.Fatalf("cooldown bypassed: err=%v calls=%d", err, calls.Load())
	}
}

func TestOperationCallerCancellationDoesNotPoisonRetry(t *testing.T) {
	s := testStore(t)
	entered := make(chan struct{})
	exited := make(chan struct{})
	c := library.NewCoordinator(s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		close(entered)
		<-ctx.Done()
		close(exited)
		return music.Playlist{}, ctx.Err()
	}), "a")
	defer c.Close()
	caller, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := c.Open(caller, "id", false); result <- err }()
	<-entered
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation: %v", err)
	}
	<-exited
	<-c.Updated("id")
	if _, failure := c.Failure("id"); failure != nil {
		t.Fatalf("caller cancellation cached as failure: %v", failure)
	}
}

func TestOperationBackgroundRetainedAndSharedManager(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Put(ctx, "a", music.Playlist{ID: "id", Name: "old", FetchedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	manager := operations.New(ctx, 1)
	defer manager.Close()
	entered := make(chan struct{})
	proceed := make(chan struct{})
	c := library.NewCoordinatorWithManager(ctx, manager, s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		close(entered)
		select {
		case <-proceed:
			return music.Playlist{ID: id, Name: "new"}, nil
		case <-ctx.Done():
			return music.Playlist{}, ctx.Err()
		}
	}), "a")
	defer c.Close()
	p, err := c.Open(ctx, "id", false)
	if err != nil || p.Status != "refreshing" {
		t.Fatalf("background open: %+v %v", p, err)
	}
	<-entered
	if manager.Active() != 1 {
		t.Fatalf("background job released: %d", manager.Active())
	}
	done := c.Updated("id")
	close(proceed)
	<-done
	p, err = s.Get(ctx, "a", "id")
	if err != nil || p.Name != "new" {
		t.Fatalf("snapshot not committed: %+v %v", p, err)
	}
}
