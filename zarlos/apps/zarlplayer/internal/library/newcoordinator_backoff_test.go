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

func TestCoordinatorBudgetBackoffSurvivesReopenForCachedAndMissing(t *testing.T) {
	store := testStore(t)
	var calls atomic.Int32
	provider := providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		calls.Add(1)
		<-ctx.Done()
		return music.Playlist{}, ctx.Err()
	})
	if err := store.Put(t.Context(), "account", music.Playlist{ID: "cached", Name: "old", FetchedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	first := library.NewCoordinator(store, provider, "account")
	p, err := first.Open(t.Context(), "cached", true)
	if err != nil || p.Status != "refresh error" || p.RefreshError == "" {
		t.Fatalf("cached budget: %+v %v", p, err)
	}
	_, err = first.Open(t.Context(), "missing", false)
	if !errors.Is(err, operations.ErrBudgetExceeded) {
		t.Fatalf("missing budget: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := library.NewCoordinator(store, provider, "account")
	defer reopened.Close()
	p, err = reopened.Open(t.Context(), "cached", true)
	if err != nil || p.Name != "old" || p.Status != "refresh error (retry later)" || p.RefreshError == "" {
		t.Fatalf("reopened cached: %+v %v", p, err)
	}
	_, err = reopened.Open(t.Context(), "missing", true)
	var budget *library.BudgetError
	if !errors.As(err, &budget) || !budget.RetryDeadline().After(time.Now()) {
		t.Fatalf("reopened missing: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("provider called during cooldown: %d", calls.Load())
	}
	for _, id := range []string{"cached", "missing"} {
		deadline, ok, e := store.OperationFailure(t.Context(), "account|context|"+id)
		if e != nil || !ok || !deadline.After(time.Now()) {
			t.Fatalf("durable %s: %v %v %v", id, deadline, ok, e)
		}
	}
}

func TestCoordinatorSuccessClearsOperationFailure(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	c := library.NewCoordinator(store, providerFunc(func(_ context.Context, id string) (music.Playlist, error) {
		return music.Playlist{ID: id, Name: "fresh"}, nil
	}), "account")
	defer c.Close()
	// The persisted operation key is part of the fixture, not coordinator state.
	if err := store.PutOperationFailure(ctx, "account|context|id", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	p, err := c.Open(ctx, "id", true)
	if err != nil || p.Name != "fresh" {
		t.Fatalf("refresh: %+v %v", p, err)
	}
	_, found, err := store.OperationFailure(ctx, "account|context|id")
	if err != nil || found {
		t.Fatalf("operation failure not cleared: %v %v", found, err)
	}
}
