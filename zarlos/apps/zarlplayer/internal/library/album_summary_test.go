package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestAlbumSummaryDurableSourcesAndIsolation(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	album := "spotify:album:0123456789ABCDEFGHIJKL"
	artist := "spotify:artist:0123456789ABCDEFGHIJKL"
	date := "2021-04-12"
	stamp := time.Now().Add(-48 * time.Hour)
	item := music.SavedItem{ID: album, Name: "Actual", Artist: "Artist", ArtistIDs: []string{"id"}, Released: date, ImageURL: "https://example.test/cover"}
	if err = s.PutArtistCatalog(ctx, "a", artist, []music.SavedItem{item}, stamp); err != nil {
		t.Fatal(err)
	}
	if err = s.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: artist, Albums: []music.SavedItem{item}, Offset: 0, NextOffset: -1, Complete: true, CheckedAt: stamp.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err = s.PutSavedCatalog(ctx, "a", "albums", []music.SavedItem{{ID: album, Name: "Saved", AddedAt: time.Now()}}, stamp.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, ok, err := s.AlbumSummary(ctx, "a", album)
	if err != nil || !ok || got.Name != item.Name || got.Released != date || got.ImageURL != item.ImageURL {
		t.Fatalf("summary: %+v %v %v", got, ok, err)
	}
	got.ArtistIDs[0] = "changed"
	got, ok, err = s.AlbumSummary(ctx, "a", album)
	if err != nil || !ok || got.ArtistIDs[0] != "id" {
		t.Fatalf("clone: %+v %v %v", got, ok, err)
	}
	if got, ok, err = s.AlbumSummary(ctx, "b", album); err != nil || ok || got.ID != "" {
		t.Fatalf("wrong account: %+v %v %v", got, ok, err)
	}
	unknown := "spotify:album:9999999999999999999999"
	if got, ok, err = s.AlbumSummary(ctx, "a", unknown); err != nil || ok || got.Released != "" {
		t.Fatalf("unknown: %+v %v %v", got, ok, err)
	}
}
