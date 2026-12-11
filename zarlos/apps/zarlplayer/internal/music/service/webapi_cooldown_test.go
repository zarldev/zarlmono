package service_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

const webAPIOtherArtist = "spotify:artist:1111111111111111111111"

// The four original test names live in external_remaining_service_fixture_test.go.
// These parity cases exercise their missing public-boundary deadline and error edges.
func TestWebAPICooldownSharedAcrossArtistsSavedAndRestartParity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		engine := newSavedMigrationEngine("a")
		long := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
		engine.fail["artists"] = &libraryauth.HTTPError{Status: 429, RetryAt: long}
		engine.fail["albums"] = &libraryauth.HTTPError{Status: 429, RetryAfter: time.Minute}
		s := newSavedMigrationService(t, store, engine, "a")
		if _, err := s.SavedCollections(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		status, deadline, found, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
		if err != nil || !found || status != 429 || !deadline.Equal(long) {
			t.Fatalf("longest shared deadline: %d %v %v %v", status, deadline, found, err)
		}
		api := &remainingWebAPI{}
		if err := s.EnableSavedLibrary(api); err != nil {
			t.Fatal(err)
		}
		_, err = s.RefreshArtistAlbums(t.Context(), webAPIOtherArtist)
		var blocked *music.ProviderHTTPError
		if !errors.As(err, &blocked) || !blocked.FromCooldown || !blocked.RetryAt.Equal(long) {
			t.Fatalf("other artist shared gate: %+v %v", blocked, err)
		}
		if calls, _ := api.counts(); calls != 0 {
			t.Fatalf("provider entered during shared gate: %d", calls)
		}
	})
}

func TestWebAPICooldownExpiryAndSingleFlightParity(t *testing.T) {
	store := newSavedMigrationStore(t)
	api := &remainingWebAPI{}
	s := remainingWebService(t, store, "a", api)
	if err := store.PutRequestState(t.Context(), "a", "spotify-library", "api", 429, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	const callers = 8
	results := make(chan error, callers)
	ctx := t.Context()
	for range callers {
		go func() { _, err := s.ArtistAlbums(ctx, webAPIOtherArtist); results <- err }()
	}
	for range callers {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if calls, _ := api.counts(); calls != 1 {
		t.Fatalf("expired shared gate fetched %d times", calls)
	}
	status, err := s.LibraryRequestStatus(t.Context())
	if err != nil || status.LocalCooldown || status.HTTPStatus != 0 {
		t.Fatalf("expired gate remained active: %+v %v", status, err)
	}
}

func TestWebAPICooldownOnlyGenuineWebAPI429Parity(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		shared  bool
	}{
		{"wrapped concrete 429", fmt.Errorf("provider: %w", &libraryauth.HTTPError{Status: 429}), true},
		{"generic status 429", &remainingStatusOnly429Error{}, false},
		{"concrete 403", &libraryauth.HTTPError{Status: 403}, false},
		{"concrete 503", &libraryauth.HTTPError{Status: 503}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newSavedMigrationStore(t)
			api := &remainingWebAPI{albumErr: tc.failure}
			s := remainingWebService(t, store, "a", api)
			_, err := s.ArtistAlbums(t.Context(), artistMigrationURI)
			if err == nil {
				t.Fatal("missing provider failure")
			}
			_, deadline, found, readErr := store.RequestState(t.Context(), "a", "spotify-library", "api")
			if readErr != nil || found != tc.shared || found && time.Until(deadline) < 50*time.Second {
				t.Fatalf("shared promotion: found=%v deadline=%v err=%v", found, deadline, readErr)
			}
			if tc.shared {
				_, err = s.RefreshArtistAlbums(t.Context(), webAPIOtherArtist)
				var blocked *music.ProviderHTTPError
				if !errors.As(err, &blocked) || !blocked.FromCooldown || blocked.RetryAfterPresent {
					t.Fatalf("fallback minute: %+v %v", blocked, err)
				}
				if calls, _ := api.counts(); calls != 1 {
					t.Fatalf("shared gate calls: %d", calls)
				}
			}
		})
	}
	t.Run("other provider 429", func(t *testing.T) {
		f := newServiceFixture(t)
		f.engine.resolve = func(context.Context, string) (music.Playlist, error) {
			return music.Playlist{}, &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}
		}
		_, err := f.Get(t.Context(), music.ALBUM, externalAlbum, music.Query{Policy: music.Revalidate, Parts: music.Metadata | music.Tracks})
		if err == nil {
			t.Fatal("missing album provider failure")
		}
		_, _, found, readErr := f.store.RequestState(t.Context(), "a", "spotify-library", "api")
		if readErr != nil || found {
			t.Fatalf("unrelated provider promoted to Web API: %v %v", found, readErr)
		}
	})
}

func TestWebAPICooldownSQLFailurePreservesProvider429Parity(t *testing.T) {
	store := newSavedMigrationStore(t)
	denial := &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}
	closed := make(chan error, 1)
	api := &remainingWebAPI{albumErr: denial, beforeReturn: func() { closed <- store.Close() }}
	s := remainingWebService(t, store, "a", api)
	_, err := s.Get(t.Context(), music.ARTIST, webAPIOtherArtist, music.Query{Parts: music.ArtistAlbumsPart, Policy: music.Revalidate})
	if closeErr := <-closed; closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, denial) || !strings.Contains(err.Error(), "write Web API cooldown") {
		t.Fatalf("provider/storage error join: %v", err)
	}
	problem := service.RefreshProblem(err, time.Time{})
	if problem.HTTPStatus != 429 || strings.Contains(problem.Status, "write Web API cooldown") {
		t.Fatalf("unsafe failure projection: %+v", problem)
	}
}
