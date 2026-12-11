package library_test

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestRefreshErrorCachedFailureAndBackoff(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	tracks := []music.Track{{URI: "one", Title: "kept"}}
	if err := s.Put(ctx, "a", music.Playlist{ID: "id", Name: "old", Tracks: tracks, FetchedAt: time.Now().Add(-2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("metadata service unavailable")
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	c := library.NewCoordinator(s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		calls.Add(1)
		close(entered)
		select {
		case <-release:
			return music.Playlist{}, failure
		case <-ctx.Done():
			return music.Playlist{}, ctx.Err()
		}
	}), "a")
	defer c.Close()

	initial, err := c.Open(ctx, "id", false)
	if err != nil || initial.Status != "refreshing" || initial.RefreshError != "" || !reflect.DeepEqual(initial.Tracks, tracks) {
		t.Fatalf("initial cached snapshot: %+v, %v", initial, err)
	}
	<-entered
	jobDone := c.Updated("id")
	close(release)
	<-jobDone

	got, err := c.Open(ctx, "id", false)
	if err != nil || !got.Cached || got.Name != "old" || !reflect.DeepEqual(got.Tracks, tracks) || got.Status != "refresh error (retry later)" || got.RefreshError != failure.Error() {
		t.Fatalf("failed cached snapshot: %+v, %v", got, err)
	}
	again, err := c.Open(ctx, "id", false)
	if err != nil || again.RefreshError != failure.Error() || again.Status != "refresh error (retry later)" || !reflect.DeepEqual(again.Tracks, tracks) || calls.Load() != 1 {
		t.Fatalf("retry backoff: %+v, %v; resolves=%d", again, err, calls.Load())
	}
	stored, err := s.Get(ctx, "a", "id")
	if err != nil || stored.RefreshError != "" {
		t.Fatalf("ephemeral error persisted: %+v, %v", stored, err)
	}
}

func TestRefreshErrorForcedFailureWithCache(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	tracks := []music.Track{{URI: "one"}}
	if err := s.Put(ctx, "a", music.Playlist{ID: "id", Name: "old", Tracks: tracks}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("provider metadata failed")
	c := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
		return music.Playlist{}, failure
	}), "a")
	defer c.Close()
	got, err := c.Open(ctx, "id", true)
	if err != nil || got.Status != "refresh error" || got.RefreshError != failure.Error() || got.Name != "old" || !reflect.DeepEqual(got.Tracks, tracks) {
		t.Fatalf("forced cached failure: %+v, %v", got, err)
	}
}

func TestRefreshErrorSuccessIsEmpty(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	tracks := []music.Track{{URI: "one"}}
	if err := s.Put(ctx, "a", music.Playlist{ID: "id", Name: "cached", Tracks: tracks}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	c := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
		calls.Add(1)
		return music.Playlist{ID: "id", Name: "updated", Tracks: tracks}, nil
	}), "a")
	defer c.Close()
	fresh, err := c.Open(ctx, "id", false)
	if err != nil || fresh.Status != "cached" || fresh.RefreshError != "" || calls.Load() != 0 {
		t.Fatalf("fresh cache: %+v, %v; resolves=%d", fresh, err, calls.Load())
	}
	updated, err := c.Open(ctx, "id", true)
	if err != nil || updated.Status != "updated" || updated.RefreshError != "" || updated.Name != "updated" || calls.Load() != 1 {
		t.Fatalf("successful full refresh: %+v, %v; resolves=%d", updated, err, calls.Load())
	}
}

func TestRefreshErrorSuccessfulCacheTouchIsEmpty(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	if err := s.Put(ctx, "a", music.Playlist{ID: "id", Name: "cached", Version: "same", FetchedAt: time.Now().Add(-2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	provider := &versionedProvider{}
	c := library.NewCoordinator(s, provider, "a")
	defer c.Close()
	got, err := c.Open(ctx, "id", true)
	if err != nil || got.Status != "updated" || got.RefreshError != "" || got.Name != "cached" || provider.checks.Load() != 1 || provider.fetches.Load() != 0 {
		t.Fatalf("successful cache touch: %+v, %v", got, err)
	}
}
