package assets_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func TestArtworkUsesSharedOperationCapacity(t *testing.T) {
	manager := operations.New(t.Context(), 1)
	defer manager.Close()
	started := make(chan struct{})
	var calls atomic.Int32
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	store, err := assets.NewWithConfig(t.Context(), t.TempDir(), music.ArtworkPolicy{}, rt, assets.Config{Operations: manager, OperationNamespace: "assets"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := "https://i.scdn.co/image/shared-capacity"
	ctx := t.Context()
	done := make(chan error, 1)
	go func() { _, _, _, e := store.Get(ctx, id, false); done <- e }()
	<-started
	if manager.Active() != 1 {
		t.Fatalf("active = %d", manager.Active())
	}
	if _, _, _, err := store.Get(ctx, id+"-other", false); !errors.Is(err, operations.ErrQueueFull) {
		t.Fatalf("capacity: %v", err)
	}
	store.Close()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("closed Get: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Get remained blocked")
	}
	if calls.Load() != 1 {
		t.Fatalf("HTTP requests = %d", calls.Load())
	}
	// Closing a store must not close the externally owned manager.
	lease, err := manager.Acquire(ctx, "unrelated", operations.Policy{}, false, func(context.Context) error { return nil })
	if err != nil {
		t.Fatalf("shared manager closed: %v", err)
	}
	defer lease.Release()
	if err := lease.Wait(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestArtworkLastLeaseCancelsFetch(t *testing.T) {
	manager := operations.New(t.Context(), 1)
	defer manager.Close()
	started := make(chan struct{})
	stopped := make(chan struct{})
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		close(stopped)
		return nil, r.Context().Err()
	})
	store, err := assets.NewWithConfig(t.Context(), "", music.ArtworkPolicy{}, rt, assets.Config{Operations: manager})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, _, _, e := store.Get(ctx, "https://i.scdn.co/image/last-lease", false); done <- e }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("last release did not stop HTTP")
	}
}
