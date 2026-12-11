package service_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

// catalogAuthMigrationAccess records only public provider calls and lifecycle.
type catalogAuthMigrationAccess struct {
	mu         sync.Mutex
	calls      []string
	authorized []string
	failure    error
	started    chan string
	release    <-chan struct{}
	closed     bool
	returned   bool
}

func (a *catalogAuthMigrationAccess) DiscoverSaved(ctx context.Context, account, kind string) ([]music.SavedItem, error) {
	a.mu.Lock()
	a.calls = append(a.calls, account+":"+kind)
	started, release, failure := a.started, a.release, a.failure
	a.mu.Unlock()
	if started != nil {
		select {
		case started <- kind:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			a.mu.Lock()
			a.returned = true
			a.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	if failure != nil {
		return nil, failure
	}
	return []music.SavedItem{{ID: catalogFixtureArtist, Name: "verified"}}, nil
}
func (a *catalogAuthMigrationAccess) Authorize(_ context.Context, account string, _ func(string)) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.authorized = append(a.authorized, account)
	return nil
}
func (a *catalogAuthMigrationAccess) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	return nil
}
func (a *catalogAuthMigrationAccess) snapshot() ([]string, []string, bool, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.calls...), append([]string(nil), a.authorized...), a.closed, a.returned
}

type catalogAuthMigrationEngine struct {
	*fixtureEngine
	muCatalog sync.Mutex
	calls     int
	started   chan struct{}
	release   <-chan struct{}
	failure   error
	lists     []music.Playlist
}

func (e *catalogAuthMigrationEngine) Discover(ctx context.Context) ([]music.Playlist, error) {
	e.muCatalog.Lock()
	e.calls++
	started, release, failure, lists := e.started, e.release, e.failure, e.lists
	e.muCatalog.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return lists, failure
}
func (e *catalogAuthMigrationEngine) count() int {
	e.muCatalog.Lock()
	defer e.muCatalog.Unlock()
	return e.calls
}
func catalogAuthMigrationService(t *testing.T, store *library.Store, engine service.Engine) *service.Service {
	t.Helper()
	s := service.New(t.Context(), store, engine, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}
func catalogAuthMigrationResult(t *testing.T, s *service.Service) music.Result {
	t.Helper()
	r, err := s.Get(t.Context(), music.COLLECTION, "saved", music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func catalogAuthMigrationWait(t *testing.T, updated <-chan struct{}) {
	t.Helper()
	if updated == nil {
		t.Fatal("missing public update notification")
	}
	select {
	case <-updated:
	case <-time.After(3 * time.Second):
		t.Fatal("update not published")
	}
}
func catalogAuthMigrationState(t *testing.T, s *service.Service) music.Collections {
	t.Helper()
	c, err := s.SavedCollections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return c
}
