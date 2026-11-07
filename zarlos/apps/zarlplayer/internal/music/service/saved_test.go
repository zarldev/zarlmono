package service_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSavedCollectionsCacheAndCoalescing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		e := newSavedMigrationEngine("a")
		e.started, e.release = make(chan string, 2), make(chan struct{})
		e.items["artists"] = []music.SavedItem{{ID: "spotify:artist:0123456789012345678901", Name: "From membership"}}
		s := newSavedMigrationService(t, store, e, "a")
		for range 3 {
			c := savedMigrationRead(t, s)
			if len(c.Artists) != 0 || c.ArtistState != "loading" {
				t.Fatalf("premature cache: %+v", c)
			}
		}
		<-e.started
		<-e.started
		if e.count("artists") != 1 || e.count("albums") != 1 {
			t.Fatalf("not coalesced: artists=%d albums=%d", e.count("artists"), e.count("albums"))
		}
		close(e.release)
		synctest.Wait()
		c := savedMigrationRead(t, s)
		if len(c.Artists) != 1 || c.Artists[0].Name != "From membership" || c.AlbumState != "empty" {
			t.Fatalf("cached: %+v", c)
		}
		e.muSaved.Lock()
		e.fail["artists"] = errors.New("offline")
		e.muSaved.Unlock()
		if err := store.PutSavedCatalog(t.Context(), "a", "artists", c.Artists, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		s.RetrySavedCollections()
		savedMigrationRead(t, s)
		synctest.Wait()
		c = savedMigrationRead(t, s)
		if len(c.Artists) != 1 || c.ArtistState != "error: offline" {
			t.Fatalf("stale on error: %+v", c)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSavedCloseCancelsAndJoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		e := newSavedMigrationEngine("a")
		e.started, e.release, e.stopped = make(chan string, 2), make(chan struct{}), make(chan string, 2)
		s := newSavedMigrationService(t, store, e, "a")
		savedMigrationRead(t, s)
		<-e.started
		<-e.started
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			select {
			case <-e.stopped:
			default:
				t.Fatal("Close returned before provider workers stopped")
			}
		}
		if _, err := s.SavedCollections(t.Context()); !errors.Is(err, context.Canceled) {
			t.Fatalf("post-close: %v", err)
		}
	})
}
