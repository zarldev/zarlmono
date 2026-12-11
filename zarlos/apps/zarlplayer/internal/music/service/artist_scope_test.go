package service_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLegacyArtistCatalogFiltersBeforePagination(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	artist := discographyArtist
	foreign := "spotify:artist:1111111111111111111111"
	items := make([]music.SavedItem, 0, 15)
	for i := range 12 {
		items = append(items, music.SavedItem{ID: fmt.Sprintf("guest-%d", i), ArtistIDs: []string{foreign}})
	}
	items = append(items, music.SavedItem{ID: "own", ArtistIDs: []string{artist, foreign}}, music.SavedItem{ID: "unknown"}, music.SavedItem{ID: "own-2", ArtistIDs: []string{artist}})
	stamp := time.Now().Add(-time.Hour)
	if err := store.PutArtistCatalog(ctx, "a", artist, items, stamp); err != nil {
		t.Fatal(err)
	}
	s := New(ctx, store, &fakeEngine{state: music.Playback{Account: "a"}}, t.TempDir(), "a")
	defer s.Close()
	page, err := s.ArtistAlbumPage(ctx, artist, 0, false)
	if err != nil || page.Scope != artistReleasesScope || !page.Complete || len(page.Albums) != 2 || page.Albums[0].ID != "own" || page.Albums[1].ID != "own-2" || !page.CheckedAt.Equal(stamp) {
		t.Fatalf("filtered full snapshot: %+v %v", page, err)
	}
	page, found, err := s.CachedArtistAlbumPage(ctx, artist, 10)
	if err != nil || !found || !page.Complete || len(page.Albums) != 0 {
		t.Fatalf("past filtered end: %+v %v %v", page, found, err)
	}
}

func TestLegacyPartialArtistPageNeverActsAsReleaseCursor(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	artist := discographyArtist
	old := music.AlbumPage{ArtistURI: artist, Offset: 0, NextOffset: 10, CheckedAt: time.Now().Add(-time.Minute), Albums: []music.SavedItem{{ID: "guest", ArtistIDs: []string{"spotify:artist:1111111111111111111111"}}, {ID: "own", ArtistIDs: []string{artist}}, {ID: "unknown"}}}
	if err := store.PutArtistPage(ctx, "a", old); err != nil {
		t.Fatal(err)
	}
	s := New(ctx, store, &fakeEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	defer s.Close()
	api := &pageAccessFake{failure: &libraryauth.HTTPError{Status: 429, RetryAfter: time.Minute}}
	if err := s.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	cached, found, err := s.CachedArtistAlbumPage(ctx, artist, 0)
	if err != nil || !found || cached.Scope != legacyArtistFallbackScope || cached.Complete || cached.NextOffset != -1 || len(cached.Albums) != 1 || cached.Albums[0].ID != "own" || api.count() != 0 {
		t.Fatalf("local partial: %+v %v %v", cached, found, err)
	}
	local, getErr := s.Get(ctx, music.ARTIST, artist, music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.ArtistAlbumsPart})
	if getErr != nil || local.State.State != music.Stale || local.State.RefreshProblem == nil {
		t.Fatalf("local partial must report refresh requirement: %+v %v", local, getErr)
	}
	page, err := s.ArtistAlbumPage(ctx, artist, 0, false)
	var httpErr *libraryauth.HTTPError
	if !errors.As(err, &httpErr) || api.count() != 1 || page.Scope != legacyArtistFallbackScope || page.NextOffset != -1 || len(page.Albums) != 1 {
		t.Fatalf("failed scoped refresh: %+v %v calls=%d", page, err, api.count())
	}
	stored, found, err := store.GetArtistPage(ctx, "a", artist, 0)
	if err != nil || !found || stored.Scope != "" || len(stored.Albums) != 3 || !stored.CheckedAt.Equal(old.CheckedAt) {
		t.Fatalf("legacy storage changed: %+v %v %v", stored, found, err)
	}
}
