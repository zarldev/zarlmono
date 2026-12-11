package service_test

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCatalogOperationsShareManagerAndSurviveCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		engine := newSavedMigrationEngine("a")
		engine.started = make(chan string, 2)
		engine.release = make(chan struct{})
		s := newSavedMigrationService(t, store, engine, "a")
		ctx, cancel := context.WithCancel(t.Context())
		if _, err := s.SavedCollections(ctx); err != nil {
			t.Fatal(err)
		}
		<-engine.started
		<-engine.started
		cancel()
		pending := catalogAuthMigrationResult(t, s)
		if pending.Updated == nil {
			t.Fatal("missing completion notification")
		}
		if _, err := s.SavedCollections(t.Context()); err != nil {
			t.Fatal(err)
		}
		if engine.count("artists") != 1 || engine.count("albums") != 1 {
			t.Fatalf("duplicate discovery: %d %d", engine.count("artists"), engine.count("albums"))
		}
		close(engine.release)
		catalogAuthMigrationWait(t, pending.Updated)
		c := catalogAuthMigrationState(t, s)
		if c.ArtistState != "empty" || c.AlbumState != "empty" {
			t.Fatalf("confirmed empty cache: %+v", c)
		}
		if _, err := s.Get(t.Context(), music.COLLECTION, "saved", music.Query{Parts: music.Metadata}); err != nil {
			t.Fatal(err)
		}
	})
}
func TestPlaylistIndexOperationUpdatedAndCached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		release := make(chan struct{})
		engine := &catalogAuthMigrationEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, started: make(chan struct{}, 1), release: release}
		s := catalogAuthMigrationService(t, store, engine)
		first := catalogAuthMigrationResult(t, s)
		<-engine.started
		joined := catalogAuthMigrationResult(t, s)
		if first.Updated == nil || joined.Updated == nil {
			t.Fatal("missing index update")
		}
		if engine.count() != 1 {
			t.Fatalf("duplicate index: %d", engine.count())
		}
		close(release)
		catalogAuthMigrationWait(t, first.Updated)
		_, checked, err := store.Catalog(t.Context(), "a")
		if err != nil || checked.IsZero() {
			t.Fatalf("confirmed index: %v %v", checked, err)
		}
		if engine.count() != 1 {
			t.Fatalf("index retried: %d", engine.count())
		}
	})
}
