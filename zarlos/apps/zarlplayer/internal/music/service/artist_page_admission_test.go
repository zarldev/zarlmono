package service_test

import (
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

// The observed timestamp models a caller's outer read before another flight
// commits. Public reads must see the durable commit even after that flight leaves.
func TestArtistPageAdmissionRechecksDurablePage(t *testing.T) {
	ctx := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	access := &artistMigrationPageAccess{}
	s := service.New(ctx, store, &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	defer func() { _ = s.Close() }()
	if err := s.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	// A missing page needs a provider request.
	if _, err := s.ArtistAlbumPage(ctx, artistMigrationURI, 20, false); err != nil || access.count() != 1 {
		t.Fatalf("missing page: %v calls=%d", err, access.count())
	}
	page := music.AlbumPage{ArtistURI: artistMigrationURI, Scope: artistMigrationScope, Offset: 0, NextOffset: 10, CheckedAt: time.Now().UTC()}
	if err := store.PutArtistPage(ctx, "a", page); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ArtistAlbumPage(ctx, artistMigrationURI, 0, false); err != nil || got.RetrievedFrom != music.Local || access.count() != 1 {
		t.Fatalf("committed page: %+v %v calls=%d", got, err, access.count())
	}
	// An explicit new refresh must reach the provider despite the fresh page.
	if _, err := s.ArtistAlbumPage(ctx, artistMigrationURI, 0, true); err != nil || access.count() != 2 {
		t.Fatalf("new refresh: %v calls=%d", err, access.count())
	}
	// An older offset belongs to the previous page-zero epoch.
	current, found, err := store.GetArtistPage(ctx, "a", artistMigrationURI, 0)
	if err != nil || !found {
		t.Fatalf("page zero: %+v %v", current, err)
	}
	old := current.CheckedAt.Add(-time.Second)
	if err := store.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: artistMigrationURI, Scope: artistMigrationScope, Offset: 10, NextOffset: 20, CheckedAt: old}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArtistAlbumPage(ctx, artistMigrationURI, 10, false); err != nil || access.count() != 3 {
		t.Fatalf("old epoch: %v calls=%d", err, access.count())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = service.New(ctx, store, &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	if got, err := s.ArtistAlbumPage(ctx, artistMigrationURI, 10, false); err != nil || got.RetrievedFrom != music.Local || access.count() != 3 {
		t.Fatalf("current epoch: %+v %v calls=%d", got, err, access.count())
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArtistAlbumPage(ctx, artistMigrationURI, 0, false); err == nil || access.count() != 3 {
		t.Fatalf("closed store must fail closed: err=%v calls=%d", err, access.count())
	}
}

func TestArtistPageAdmissionConcurrentForcedRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newServiceFixture(t)
		ctx := t.Context()
		release := make(chan struct{})
		access := &artistMigrationPageAccess{started: make(chan struct{}, 1), release: release}
		if err := f.EnableSavedLibrary(access); err != nil {
			t.Fatal(err)
		}
		const callers = 8
		var wg sync.WaitGroup
		results := make(chan error, callers)
		wg.Add(1)
		go func() { defer wg.Done(); _, err := f.ArtistAlbumPage(ctx, artistMigrationURI, 0, true); results <- err }()
		select {
		case <-access.started:
		case <-time.After(5 * time.Second):
			close(release)
			wg.Wait()
			t.Fatal("provider did not start")
		}
		for i := 1; i < callers; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); _, err := f.ArtistAlbumPage(ctx, artistMigrationURI, 0, true); results <- err }()
		}
		// Keep the provider blocked while all callers enter the public operation.
		// A completed flight must not cause additional provider requests from joiners.
		synctest.Wait()
		close(release)
		wg.Wait()
		close(results)
		for err := range results {
			if err != nil {
				t.Fatal(err)
			}
		}
		if access.count() != 1 {
			t.Fatalf("concurrent forced refresh fetched %d times", access.count())
		}
		_, err := f.ArtistAlbumPage(ctx, artistMigrationURI, 0, true)
		if err != nil || access.count() != 2 {
			t.Fatalf("new forced refresh: %v calls=%d", err, access.count())
		}
	})
}
