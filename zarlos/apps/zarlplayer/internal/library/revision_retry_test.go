package library_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func revisionFixture(name, version string) music.Playlist {
	return music.Playlist{ID: "id", Name: name, Version: version, Tracks: []music.Track{{URI: "spotify:track:0123456789012345678901", Title: name}, {URI: "spotify:track:0123456789012345678902", Title: "second"}}}
}

func TestRevisionRetrySnapshot(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		cached, secondChanged bool
	}{
		{"cached success", true, false}, {"cached still changing", true, true}, {"uncached still changing", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			old := revisionFixture("old", "old-rev")
			old.FetchedAt = time.Now().Add(-2 * time.Hour)
			if tc.cached {
				if err := s.Put(t.Context(), "a", old); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int32
			c := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
				n := calls.Add(1)
				if n == 1 || tc.secondChanged {
					return revisionFixture("partial", "mixed"), fmt.Errorf("wrapped: %w", music.ErrPlaylistChanged)
				}
				return revisionFixture("new", "new-rev"), nil
			}), "a")
			defer c.Close()
			p, err := c.Open(t.Context(), "id", true)
			if calls.Load() != 2 {
				t.Fatalf("resolve calls: %d", calls.Load())
			}
			stored, getErr := s.Get(t.Context(), "a", "id")
			if tc.secondChanged {
				if tc.cached {
					if err != nil || p.Name != "old" || p.RefreshError != "wrapped: "+music.ErrPlaylistChanged.Error() || p.Status != "refresh error" {
						t.Fatalf("cached failure: %+v %v", p, err)
					}
					if getErr != nil || stored.Name != "old" || stored.Version != "old-rev" || !stored.FetchedAt.Equal(old.FetchedAt) || !reflect.DeepEqual(stored.Tracks, old.Tracks) {
						t.Fatalf("cached snapshot changed: %+v %v", stored, getErr)
					}
					again, e := c.Open(t.Context(), "id", true)
					if e != nil || again.Status != "refresh error (retry later)" || again.RefreshError == "" || calls.Load() != 2 {
						t.Fatalf("cooldown: %+v %v, calls=%d", again, e, calls.Load())
					}
				} else if !errors.Is(err, music.ErrPlaylistChanged) || !errors.Is(getErr, library.ErrNotFound) || p.ID != "" {
					t.Fatalf("uncached partial persisted: %+v %v, get=%v", p, err, getErr)
				}
			} else if err != nil || getErr != nil || p.Name != "new" || stored.Name != "new" || stored.Version != "new-rev" || len(stored.Tracks) != 2 || stored.Tracks[0].Title != "new" || p.RefreshError != "" || p.Status != "updated" || stored.FetchedAt.IsZero() {
				t.Fatalf("retry success: %+v %v; stored %+v %v", p, err, stored, getErr)
			}
		})
	}
}

func TestRevisionRetryOnlyChangedAndStable(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		want    int
	}{
		{"missing revision", music.ErrPlaylistRevisionUnavailable, 1},
		{"HTTP 429", errors.New("HTTP 429"), 1},
		{"stable", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			var calls atomic.Int32
			c := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
				calls.Add(1)
				if tc.failure != nil {
					return music.Playlist{}, tc.failure
				}
				return revisionFixture("stable", "v"), nil
			}), "a")
			defer c.Close()
			p, err := c.Open(t.Context(), "id", false)
			if calls.Load() != int32(tc.want) || !errors.Is(err, tc.failure) || (tc.failure == nil && (p.Name != "stable" || p.Status != "updated")) {
				t.Fatalf("result %+v %v calls %d", p, err, calls.Load())
			}
		})
	}
}

type revisionVersionProvider struct {
	check   func(context.Context, string) (string, error)
	resolve providerFunc
}

func (p revisionVersionProvider) CheckVersion(ctx context.Context, id string) (string, error) {
	return p.check(ctx, id)
}
func (p revisionVersionProvider) Resolve(ctx context.Context, id string) (music.Playlist, error) {
	return p.resolve(ctx, id)
}

func TestRevisionCheckVersionPaths(t *testing.T) {
	for _, tc := range []struct {
		name     string
		version  string
		checkErr error
		resolves int
	}{
		{"unchanged", "old-rev", nil, 0},
		{"mismatch", "new-rev", nil, 1},
		{"check error", "", errors.New("HTTP 429"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			old := revisionFixture("old", "old-rev")
			old.FetchedAt = time.Now().Add(-2 * time.Hour)
			if err := s.Put(t.Context(), "a", old); err != nil {
				t.Fatal(err)
			}
			var checks, resolves atomic.Int32
			provider := revisionVersionProvider{
				check: func(context.Context, string) (string, error) { checks.Add(1); return tc.version, tc.checkErr },
				resolve: func(context.Context, string) (music.Playlist, error) {
					resolves.Add(1)
					return revisionFixture("new", "new-rev"), nil
				},
			}
			c := library.NewCoordinator(s, provider, "a")
			defer c.Close()
			p, err := c.Open(t.Context(), "id", true)
			if checks.Load() != 1 || resolves.Load() != int32(tc.resolves) || (tc.checkErr != nil && (err != nil || p.RefreshError != tc.checkErr.Error())) || (tc.checkErr == nil && (err != nil || p.RefreshError != "")) {
				t.Fatalf("result: %+v %v, checks=%d resolves=%d", p, err, checks.Load(), resolves.Load())
			}
		})
	}
}

func TestRevisionRetryCanceledAndClose(t *testing.T) {
	for _, closeCoordinator := range []bool{false, true} {
		t.Run(fmt.Sprint("close=", closeCoordinator), func(t *testing.T) {
			s := testStore(t)
			entered := make(chan struct{})
			var calls atomic.Int32
			c := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
				calls.Add(1)
				close(entered)
				return music.Playlist{}, music.ErrPlaylistChanged
			}), "a")
			ctx, cancel := context.WithCancel(t.Context())
			result := make(chan error, 1)
			go func() { _, err := c.Open(ctx, "id", false); result <- err }()
			<-entered
			if closeCoordinator {
				if err := c.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
				if err := c.Close(); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("open did not finish")
			}
			if calls.Load() != 1 {
				t.Fatalf("second resolve after cancel: %d", calls.Load())
			}
		})
	}
}

func TestRevisionRetryConcurrentWaiters(t *testing.T) {
	s := testStore(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	c := library.NewCoordinator(s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
				return music.Playlist{}, music.ErrPlaylistChanged
			case <-ctx.Done():
				return music.Playlist{}, ctx.Err()
			}
		}
		return revisionFixture("new", "v"), nil
	}), "a")
	defer c.Close()
	type result struct {
		p   music.Playlist
		err error
	}
	outcomes := make(chan result, 4)
	requestContext := t.Context()
	go func() { p, e := c.Open(requestContext, "id", true); outcomes <- result{p, e} }()
	<-entered
	for range 3 {
		go func() { p, e := c.Open(requestContext, "id", true); outcomes <- result{p, e} }()
	}
	// Allow concurrent callers to join the single keyed operation before release.
	time.Sleep(50 * time.Millisecond)
	close(release)
	for range 4 {
		r := <-outcomes
		if r.err != nil || r.p.Name != "new" {
			t.Fatalf("waiter: %+v", r)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("coalescing calls: %d", calls.Load())
	}
}
