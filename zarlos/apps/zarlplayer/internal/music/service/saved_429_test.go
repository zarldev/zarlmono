package service_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSaved429RetryAfterSurvivesExplicitRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		cached := []music.SavedItem{{ID: "spotify:artist:0123456789012345678901", Name: "Cached"}}
		if err := store.PutSavedCatalog(t.Context(), "a", "artists", cached, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		e := newSavedMigrationEngine("a")
		e.fail["artists"] = fmt.Errorf("wrapped: %w", &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour})
		e.fail["albums"] = errors.New("temporary")
		e.started, e.release = make(chan string, 2), make(chan struct{})
		s := newSavedMigrationService(t, store, e, "a")
		before := time.Now()
		savedMigrationRead(t, s)
		seen := map[string]bool{<-e.started: true}
		seen[<-e.started] = true
		if len(seen) != 2 {
			t.Fatalf("initial workers: %v", seen)
		}
		close(e.release)
		synctest.Wait()
		got := savedMigrationRead(t, s)
		if len(got.Artists) != 1 || got.Artists[0].Name != "Cached" || !strings.Contains(got.ArtistState, "429") || got.AlbumState != "error: temporary" {
			t.Fatalf("retained failure: %+v", got)
		}
		_, checked, err := store.SavedCatalog(t.Context(), "a", "artists")
		if err != nil || time.Since(checked) < 30*time.Minute {
			t.Fatalf("429 stamped cache: %v %v", checked, err)
		}
		status, globalDeadline, found, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
		if err != nil || !found || status != 429 || globalDeadline.Before(before.Add(time.Hour)) || globalDeadline.After(time.Now().Add(time.Hour)) {
			t.Fatalf("shared deadline: %d %v %v %v", status, globalDeadline, found, err)
		}
		// The generic failure waits one minute; the shared 429 still blocks both kinds.
		time.Sleep(time.Minute - time.Second)
		savedMigrationRead(t, s)
		synctest.Wait()
		if e.count("albums") != 1 {
			t.Fatal("generic error retried before one minute")
		}
		s.RetrySavedCollections()
		for range 3 {
			savedMigrationRead(t, s)
		}
		synctest.Wait()
		if e.count("artists") != 1 || e.count("albums") != 1 {
			t.Fatalf("retry bypassed shared 429: artists=%d albums=%d", e.count("artists"), e.count("albums"))
		}
		_, preserved, found, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
		if err != nil || !found || !preserved.Equal(globalDeadline) {
			t.Fatalf("retry changed deadline: %v %v %v", preserved, found, err)
		}
		// Advance real domain time in the fake-clock bubble, not private deadlines.
		time.Sleep(time.Until(globalDeadline) + time.Second)
		if err := store.PutSavedCatalog(t.Context(), "a", "artists", cached, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := store.PutSavedCatalog(t.Context(), "a", "albums", nil, time.Now()); err != nil {
			t.Fatal(err)
		}
		e.muSaved.Lock()
		e.started, e.release = make(chan string, 2), make(chan struct{})
		e.muSaved.Unlock()
		for range 3 {
			savedMigrationRead(t, s)
		}
		seen = map[string]bool{<-e.started: true}
		seen[<-e.started] = true
		if len(seen) != 2 || e.count("artists") != 2 || e.count("albums") != 2 {
			t.Fatalf("forced fresh retry not coalesced after expiry: %v artists=%d albums=%d", seen, e.count("artists"), e.count("albums"))
		}
		close(e.release)
		synctest.Wait()
	})
}
