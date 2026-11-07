package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSavedCooldownAcrossServices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		cached := []music.SavedItem{{ID: "artist", Name: "Cached"}}
		if err := store.PutSavedCatalog(t.Context(), "a", "artists", cached, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		e := newSavedMigrationEngine("a")
		e.fail["artists"], e.fail["albums"] = &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}, &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}
		first := newSavedMigrationService(t, store, e, "a")
		savedMigrationRead(t, first)
		synctest.Wait()
		if err := first.Close(); err != nil {
			t.Fatal(err)
		}
		original := e.count("artists")
		e.muSaved.Lock()
		e.fail = make(map[string]error)
		e.muSaved.Unlock()
		second := newSavedMigrationService(t, store, e, "a")
		second.RetrySavedCollections()
		for range 2 {
			got := savedMigrationRead(t, second)
			if len(got.Artists) != 1 || !strings.Contains(got.ArtistState, "429") {
				t.Fatalf("cached cooldown: %+v", got)
			}
		}
		synctest.Wait()
		if e.count("artists") != original {
			t.Fatalf("restart bypassed cooldown: %d -> %d", original, e.count("artists"))
		}
		status, deadline, found, err := store.RequestState(t.Context(), "a", "spotify-library:saved", "artists")
		if err != nil || !found || status != 429 || time.Until(deadline) < 50*time.Minute {
			t.Fatalf("deadline: %d %v %v %v", status, deadline, found, err)
		}
		if err := store.ClearRequestState(t.Context(), "a", "spotify-library:saved", "artists"); err != nil {
			t.Fatal(err)
		}
		status, shared, found, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
		if err != nil || !found || status != 429 || time.Until(shared) < 50*time.Minute {
			t.Fatalf("shared deadline: %d %v %v %v", status, shared, found, err)
		}
		second.RetrySavedCollections()
		got := savedMigrationRead(t, second)
		if len(got.Artists) != 1 || !strings.Contains(got.ArtistState, "429") {
			t.Fatalf("shared cooldown after per-item clear: %+v", got)
		}
		synctest.Wait()
		if e.count("artists") != original {
			t.Fatalf("per-item clear bypassed shared cooldown: %d", e.count("artists"))
		}
		if err := store.ClearRequestState(t.Context(), "a", "spotify-library", "api"); err != nil {
			t.Fatal(err)
		}
		second.RetrySavedCollections()
		savedMigrationRead(t, second)
		synctest.Wait()
		if e.count("artists") != original+1 {
			t.Fatalf("retry after expiry: %d", e.count("artists"))
		}
		_, _, found, err = store.RequestState(t.Context(), "a", "spotify-library:saved", "artists")
		if err != nil || found {
			t.Fatalf("success did not clear cooldown: %v %v", found, err)
		}
	})
}

type savedMigrationCatalog struct {
	calls   int
	failure error
}

func (*savedMigrationCatalog) DiscoverSaved(context.Context, string, string) ([]music.SavedItem, error) {
	return nil, nil
}
func (*savedMigrationCatalog) Close() error { return nil }
func (a *savedMigrationCatalog) DiscoverArtistAlbumPage(_ context.Context, _ string, artist string, offset int) (music.AlbumPage, error) {
	a.calls++
	return music.AlbumPage{ArtistURI: artist, Scope: "artist-releases-v1", Offset: offset, Complete: true, NextOffset: -1}, a.failure
}

func TestArtistCooldownAcrossServices(t *testing.T) {
	store := newSavedMigrationStore(t)
	e := newSavedMigrationEngine("a")
	api := &savedMigrationCatalog{failure: &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}}
	first := newSavedMigrationService(t, store, e, "a")
	if err := first.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	artist := "spotify:artist:0123456789012345678901"
	_, err := first.ArtistAlbums(t.Context(), artist)
	var httpErr *libraryauth.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 429 {
		t.Fatalf("initial: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	api.failure = nil
	second := newSavedMigrationService(t, store, e, "a")
	if err := second.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	_, err = second.RefreshArtistAlbums(t.Context(), artist)
	if !errors.As(err, &httpErr) || httpErr.Status != 429 {
		t.Fatalf("restart: %v", err)
	}
	if api.calls != 1 {
		t.Fatalf("restart fetched: %d", api.calls)
	}
	other := "spotify:artist:1111111111111111111111"
	_, err = second.ArtistAlbums(t.Context(), other)
	if !errors.As(err, &httpErr) || httpErr.Status != 429 {
		t.Fatalf("other artist shared cooldown: %v", err)
	}
	if api.calls != 1 {
		t.Fatalf("other artist bypassed shared cooldown: %d", api.calls)
	}
	if err := store.ClearRequestState(t.Context(), "a", "spotify-library", "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := second.ArtistAlbums(t.Context(), other); err != nil {
		t.Fatalf("other artist after shared expiry: %v", err)
	}
	if api.calls != 2 {
		t.Fatalf("other artist after shared expiry calls: %d", api.calls)
	}
	_, err = second.RefreshArtistAlbums(t.Context(), artist)
	if !errors.As(err, &httpErr) || httpErr.Status != 429 {
		t.Fatalf("original artist per-item cooldown: %v", err)
	}
	if api.calls != 2 {
		t.Fatalf("original artist bypassed per-item cooldown: %d", api.calls)
	}
}
