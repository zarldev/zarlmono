package service_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

// savedMigrationEngine owns the provider's observable calls and blocking controls.
type savedMigrationEngine struct {
	*fixtureEngine
	muSaved sync.Mutex
	calls   map[string]int
	fail    map[string]error
	items   map[string][]music.SavedItem
	started chan string
	release chan struct{}
	stopped chan string
}

func (e *savedMigrationEngine) DiscoverSaved(ctx context.Context, kind string) ([]music.SavedItem, error) {
	e.muSaved.Lock()
	e.calls[kind]++
	items, err := e.items[kind], e.fail[kind]
	started, release, stopped := e.started, e.release, e.stopped
	e.muSaved.Unlock()
	if stopped != nil {
		defer func() { stopped <- kind }()
	}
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
			return nil, ctx.Err()
		}
	}
	return items, err
}

func (e *savedMigrationEngine) count(kind string) int {
	e.muSaved.Lock()
	defer e.muSaved.Unlock()
	return e.calls[kind]
}

func newSavedMigrationStore(t *testing.T) *library.Store {
	t.Helper()
	store, err := library.Open(filepath.Join(t.TempDir(), "saved.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func newSavedMigrationEngine(account string) *savedMigrationEngine {
	return &savedMigrationEngine{
		fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: account}},
		calls:         make(map[string]int), fail: make(map[string]error), items: make(map[string][]music.SavedItem),
	}
}

func newSavedMigrationService(t *testing.T, store *library.Store, engine *savedMigrationEngine, account string) *service.Service {
	t.Helper()
	s := service.New(t.Context(), store, engine, t.TempDir(), account)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func savedMigrationRead(t *testing.T, s *service.Service) music.Collections {
	t.Helper()
	value, err := s.SavedCollections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return value
}
