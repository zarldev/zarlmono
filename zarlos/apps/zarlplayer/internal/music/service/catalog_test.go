package service_test

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestSavedIndexDoesNotPretendTrackSnapshotExists(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		engine := &catalogAuthMigrationEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, lists: []music.Playlist{{ID: "spotify:playlist:0123456789012345678901", Name: "Saved, not fetched"}}}
		s := catalogAuthMigrationService(t, store, engine)
		first := catalogAuthMigrationResult(t, s)
		catalogAuthMigrationWait(t, first.Updated)
		for range 20 {
			if _, err := s.Library(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if engine.count() != 1 {
			t.Fatalf("index repeatedly fetched: %d", engine.count())
		}
		lists, err := s.Library(t.Context())
		if err != nil || len(lists) != 1 || len(lists[0].Tracks) != 0 {
			t.Fatalf("catalog %+v %v", lists, err)
		}
		if _, err = store.Get(t.Context(), "a", lists[0].ID); !errors.Is(err, library.ErrNotFound) {
			t.Fatalf("metadata became complete snapshot: %v", err)
		}
	})
}
func TestNoCatalogRequiresUnlockButKeepsCachedBrowsing(t *testing.T) {
	store := newSavedMigrationStore(t)
	engine := &fixtureEngine{state: music.Playback{Account: "a"}}
	s := catalogAuthMigrationService(t, store, engine)
	if _, err := s.Library(t.Context()); !errors.Is(err, service.ErrLibraryNotConnected) {
		t.Fatalf("unconnected catalog: %v", err)
	}
	if err := store.Put(t.Context(), "a", music.Playlist{ID: "cached", Name: "Previously saved"}); err != nil {
		t.Fatal(err)
	}
	lists, err := s.Library(t.Context())
	if err != nil || len(lists) != 1 {
		t.Fatalf("offline cache: %+v %v", lists, err)
	}
}
func TestCatalogLoadingVersusConfirmedEmpty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		release := make(chan struct{})
		engine := &catalogAuthMigrationEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, started: make(chan struct{}, 1), release: release}
		s := catalogAuthMigrationService(t, store, engine)
		if _, err := s.Library(t.Context()); !errors.Is(err, service.ErrLibraryLoading) {
			t.Fatalf("pending: %v", err)
		}
		<-engine.started
		initial := catalogAuthMigrationResult(t, s)
		close(release)
		catalogAuthMigrationWait(t, initial.Updated)
		lists, err := s.Library(t.Context())
		if err != nil || len(lists) != 0 {
			t.Fatalf("confirmed empty: %+v %v", lists, err)
		}
	})
}
func TestCatalogFailureIsNotEmptySuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		release := make(chan struct{})
		engine := &catalogAuthMigrationEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, started: make(chan struct{}, 1), release: release, failure: errors.New("rootlist unavailable")}
		s := catalogAuthMigrationService(t, store, engine)
		_, _ = s.Library(t.Context())
		<-engine.started
		initial := catalogAuthMigrationResult(t, s)
		close(release)
		catalogAuthMigrationWait(t, initial.Updated)
		_, err := s.Library(t.Context())
		if err == nil || err.Error() != "saved playlists unavailable" || errors.Is(err, engine.failure) {
			t.Fatalf("failure masked or leaked: %v", err)
		}
	})
}
func TestSavedCollectionsRetainArtistWhilePlaylistsPending(t *testing.T) {
	store := newSavedMigrationStore(t)
	artist := music.SavedItem{ID: catalogFixtureArtist, Name: "Known"}
	for kind, items := range map[string][]music.SavedItem{"artists": {artist}, "albums": nil} {
		if err := store.PutSavedCatalog(t.Context(), "a", kind, items, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	release := make(chan struct{})
	engine := &catalogAuthMigrationEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, started: make(chan struct{}, 1), release: release}
	s := catalogAuthMigrationService(t, store, engine)
	t.Cleanup(func() { close(release) })
	r := catalogAuthMigrationResult(t, s)
	v, ok := r.Value.(music.CollectionDetails)
	if !ok || len(v.Collections.Artists) != 1 || v.PlaylistProblem == nil || v.PlaylistProblem.Category != "pending" {
		t.Fatalf("component retrieval: %+v", r)
	}
	if _, err := s.Library(t.Context()); !errors.Is(err, service.ErrLibraryLoading) {
		t.Fatalf("playlists: %v", err)
	}
	c := catalogAuthMigrationState(t, s)
	if len(c.Artists) != 1 {
		t.Fatalf("saved: %+v", c)
	}
}
func TestStaleEmptyCatalogIsLoadingDuringDiscovery(t *testing.T) {
	store := newSavedMigrationStore(t)
	release := make(chan struct{})
	engine := &catalogAuthMigrationEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, release: release}
	s := catalogAuthMigrationService(t, store, engine)
	t.Cleanup(func() { close(release) })
	if err := store.PutCatalog(t.Context(), "a", nil, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Library(t.Context()); !errors.Is(err, service.ErrLibraryLoading) {
		t.Fatalf("stale empty: %v", err)
	}
}
func TestEmptyCachedCatalogStillRequiresUnlock(t *testing.T) {
	store := newSavedMigrationStore(t)
	engine := &fixtureEngine{state: music.Playback{Account: "a"}}
	s := catalogAuthMigrationService(t, store, engine)
	if err := store.PutCatalog(t.Context(), "a", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Library(t.Context()); !errors.Is(err, service.ErrLibraryNotConnected) {
		t.Fatalf("locked empty: %v", err)
	}
}
