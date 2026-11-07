package service_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLibraryRequestStatusDeadlineIdentityAndFence(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	deadline := time.Now().Add(48 * time.Hour).UTC()
	if err := f.store.PutRequestState(ctx, "a", "spotify-library", "api", 429, deadline); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutRequestState(ctx, "b", "spotify-library", "api", 429, time.Now().Add(7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := f.LibraryRequestStatus(ctx)
	if err != nil || got != (music.RequestStatus{Operation: "Spotify Web API", HTTPStatus: 429, RetryAt: deadline, LocalCooldown: true}) {
		t.Fatalf("status: %+v %v", got, err)
	}
	access := &catalogFixture429Access{}
	if err := f.EnableSavedLibrary(access); err != nil {
		t.Fatal(err)
	}
	collections, err := f.SavedCollections(ctx)
	if err != nil || !strings.Contains(collections.ArtistState, "429") || !strings.Contains(collections.AlbumState, "429") {
		t.Fatalf("saved cooldowns: %+v %v", collections, err)
	}
	_, err = f.Get(ctx, music.ARTIST, catalogFixtureArtist, music.Query{Parts: music.ArtistAlbumsPart, Policy: music.Revalidate})
	var cooldown *libraryauth.HTTPError
	if !errors.As(err, &cooldown) || cooldown.Status != 429 || !cooldown.RetryAt.Equal(deadline) || !cooldown.FromCooldown || cooldown.RetryAfterPresent || cooldown.Operation != "artist albums" || access.calls.Load() != 0 {
		t.Fatalf("artist albums cooldown: %+v %v calls=%d", cooldown, err, access.calls.Load())
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := f.LibraryRequestStatus(cancelled); !errors.Is(err, context.Canceled) || got != (music.RequestStatus{}) {
		t.Fatalf("cancel: %+v %v", got, err)
	}
	// A service bound to the old account cannot disclose the new playback identity's state.
	f.engine.mu.Lock()
	f.engine.state.Account = "b"
	f.engine.mu.Unlock()
	if got, err := f.LibraryRequestStatus(ctx); err != nil || got != (music.RequestStatus{}) {
		t.Fatalf("identity: %+v %v", got, err)
	}
	f.engine.mu.Lock()
	f.engine.state.Account = "a"
	f.engine.mu.Unlock()
	if err := f.store.ClearRequestState(ctx, "a", "spotify-library", "api"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutRequestState(ctx, "a", "spotify-library", "api", 429, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if got, err := f.LibraryRequestStatus(ctx); err != nil || got != (music.RequestStatus{}) {
		t.Fatalf("expired: %+v %v", got, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := f.LibraryRequestStatus(ctx); !errors.Is(err, context.Canceled) || got != (music.RequestStatus{}) {
		t.Fatalf("closed: %+v %v", got, err)
	}
}

func TestRequestFailureAbsoluteDeadlineFallbackAndBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		e := newSavedMigrationEngine("a")
		s := newSavedMigrationService(t, store, e, "a")
		ctx := t.Context()
		at := time.Now().Add(48 * time.Hour).UTC()
		e.fail["artists"] = &libraryauth.HTTPError{Status: 429, RetryAt: at, RetryAfter: time.Minute, RetryAfterPresent: true}
		e.fail["albums"] = &libraryauth.HTTPError{Status: 429, RetryAfter: time.Minute}
		if _, err := s.SavedCollections(ctx); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		_, got, found, err := store.RequestState(ctx, "a", "spotify-library", "api")
		if err != nil || !found || !got.Equal(at) {
			t.Fatalf("absolute/preserved: %v %v %v", got, found, err)
		}
		// Retry each saved kind after clearing both the shared state and its local backoff.
		if err := store.ClearRequestState(ctx, "a", "spotify-library", "api"); err != nil {
			t.Fatal(err)
		}
		s.RetrySavedCollections()
		e.muSaved.Lock()
		e.fail["albums"] = &libraryauth.HTTPError{Status: 429}
		e.fail["artists"] = nil
		e.muSaved.Unlock()
		if _, err := s.SavedCollections(ctx); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		_, fallback, found, err := store.RequestState(ctx, "a", "spotify-library:saved", "albums")
		if err != nil || !found || time.Until(fallback) < 50*time.Second || time.Until(fallback) > time.Minute {
			t.Fatalf("fallback: %v %v %v", fallback, found, err)
		}
		if err := store.ClearRequestState(ctx, "a", "spotify-library", "api"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute + time.Second)
		s.RetrySavedCollections()
		e.muSaved.Lock()
		e.fail["albums"] = &libraryauth.HTTPError{Status: 429, RetryAt: time.Now().Add(7 * 24 * time.Hour)}
		e.muSaved.Unlock()
		if _, err := s.SavedCollections(ctx); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		_, week, found, err := store.RequestState(ctx, "a", "spotify-library", "api")
		if err != nil || !found || time.Until(week) < 6*24*time.Hour {
			t.Fatalf("week: %v %v %v", week, found, err)
		}
		if err := store.ClearRequestState(ctx, "a", "spotify-library", "api"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(7*24*time.Hour + time.Second)
		s.RetrySavedCollections()
		e.muSaved.Lock()
		e.fail["albums"] = &libraryauth.HTTPError{Status: 429, RetryAt: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)}
		e.muSaved.Unlock()
		if _, err := s.SavedCollections(ctx); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		_, bound, found, err := store.RequestState(ctx, "a", "spotify-library", "api")
		if err != nil || !found || !bound.Equal(time.Unix(0, math.MaxInt64).UTC()) {
			t.Fatalf("bound: %v %v %v", bound, found, err)
		}
	})
}
