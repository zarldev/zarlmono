package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type savedStatusError struct{ code int }

func (e savedStatusError) Error() string       { return "saved page HTTP 403" }
func (e savedStatusError) HTTPStatusCode() int { return e.code }

func TestSavedForbiddenRetryScopeAndRetention(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		cached := []music.SavedItem{{ID: "spotify:artist:0123456789012345678901", Name: "Cached"}}
		if err := store.PutSavedCatalog(t.Context(), "a", "artists", cached, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		e := newSavedMigrationEngine("a")
		e.fail["artists"], e.fail["albums"] = savedStatusError{403}, errors.New("temporary")
		s := newSavedMigrationService(t, store, e, "a")
		savedMigrationRead(t, s)
		synctest.Wait()
		got := savedMigrationRead(t, s)
		if len(got.Artists) != 1 || got.Artists[0].Name != "Cached" || !strings.Contains(got.ArtistState, "403") || got.AlbumState != "error: temporary" {
			t.Fatalf("cached forbidden: %+v", got)
		}
		_, checked, err := store.SavedCatalog(t.Context(), "a", "artists")
		if err != nil || time.Since(checked) < 30*time.Minute {
			t.Fatalf("failure stamped cache: %v %v", checked, err)
		}
		// Let the ordinary one-minute retry expire; a forbidden kind stays denied.
		time.Sleep(time.Minute + time.Second)
		savedMigrationRead(t, s)
		synctest.Wait()
		if e.count("artists") != 1 || e.count("albums") != 2 {
			t.Fatalf("denial scope: artists=%d albums=%d", e.count("artists"), e.count("albums"))
		}
		// A distinct public service owner uses account b's namespace. Account a's
		// persisted denial must not prevent b from consulting its provider.
		otherEngine := newSavedMigrationEngine("b")
		otherEngine.fail["artists"], otherEngine.fail["albums"] = savedStatusError{403}, errors.New("temporary")
		other := newSavedMigrationService(t, store, otherEngine, "b")
		savedMigrationRead(t, other)
		synctest.Wait()
		if otherEngine.count("artists") != 1 || e.count("artists") != 1 {
			t.Fatalf("account isolation: a=%d b=%d", e.count("artists"), otherEngine.count("artists"))
		}
		if err := other.Close(); err != nil {
			t.Fatal(err)
		}
		if err := store.PutSavedCatalog(t.Context(), "a", "artists", cached, time.Now()); err != nil {
			t.Fatal(err)
		}
		e.muSaved.Lock()
		e.started, e.release = make(chan string, 4), make(chan struct{})
		e.muSaved.Unlock()
		s.RetrySavedCollections()
		if e.count("artists") != 1 {
			t.Fatal("retry started network work")
		}
		for range 3 {
			savedMigrationRead(t, s)
		}
		<-e.started
		<-e.started
		if e.count("artists") != 2 {
			t.Fatalf("retry not coalesced: %d", e.count("artists"))
		}
		close(e.release)
		synctest.Wait()
		time.Sleep(time.Minute + time.Second)
		savedMigrationRead(t, s)
		synctest.Wait()
		if e.count("artists") != 2 {
			t.Fatalf("automatic retry after 403: %d", e.count("artists"))
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s.RetrySavedCollections()
		if _, err := s.SavedCollections(t.Context()); !errors.Is(err, context.Canceled) {
			t.Fatalf("closed service: %v", err)
		}
	})
}
