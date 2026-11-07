package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestCachedBrowseLocalOnlyAndIdentity(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	db := f.store
	s := f.Service
	artist := "spotify:artist:0123456789ABCDEFGHIJKL"
	album := "spotify:album:0123456789ABCDEFGHIJKL"
	checked := time.Now().Add(-72 * time.Hour)
	item := music.SavedItem{ID: album, Name: "Real", ArtistIDs: []string{artist}, Released: "2020-02", Label: "Label", ImageURL: "https://example.test/cover"}
	if err := db.PutArtistCatalog(ctx, "a", artist, []music.SavedItem{item}, checked); err != nil {
		t.Fatal(err)
	}
	page, found, err := s.CachedArtistAlbumPage(ctx, artist, 0)
	if err != nil || !found || !page.Complete || page.Albums[0].Released != "2020-02" || page.CheckedAt.IsZero() {
		t.Fatalf("full: %+v %v %v", page, found, err)
	}
	page.Albums[0].ArtistIDs[0] = "mutated"
	page, found, err = s.CachedArtistAlbumPage(ctx, artist, 0)
	if err != nil || !found || page.Albums[0].ArtistIDs[0] != artist {
		t.Fatalf("clone: %+v %v %v", page, found, err)
	}
	page, found, err = s.CachedArtistAlbumPage(ctx, artist, 10)
	if err != nil || !found || !page.Complete || page.Albums == nil || len(page.Albums) != 0 {
		t.Fatalf("past complete: %+v %v %v", page, found, err)
	}
	if err = db.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: artist, Scope: "artist-releases-v1", Albums: []music.SavedItem{{ID: album, Name: "Newer", Released: "2024", ArtistIDs: []string{artist}}}, Offset: 0, Complete: true, NextOffset: -1, CheckedAt: checked.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	page, found, err = s.CachedArtistAlbumPage(ctx, artist, 0)
	if err != nil || !found || page.Albums[0].Name != "Newer" {
		t.Fatalf("newer: %+v %v %v", page, found, err)
	}
	details, err := s.Get(ctx, music.ALBUM, album, music.Query{Policy: music.LocalOnly, Parts: music.Metadata})
	if err != nil || details.State.Parts != music.Metadata || details.Value.(music.Album).Label != "Label" {
		t.Fatalf("summary: %+v %v", details, err)
	}
	fixture := music.Playlist{ID: album, Name: "Context", Tracks: []music.Track{{URI: "spotify:track:0123456789ABCDEFGHIJKL", Label: "Track Label", Released: "2018-03-01"}}}
	if err = db.Put(ctx, "a", fixture); err != nil {
		t.Fatal(err)
	}
	details, err = s.Get(ctx, music.ALBUM, album, music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.Tracks})
	if err != nil || details.State.Parts&music.Tracks == 0 || details.Value.(music.Album).Label != "Track Label" || details.Value.(music.Album).Released != "2018-03-01" {
		t.Fatalf("full snapshot must project known track context: %+v %v", details, err)
	}
	f.engine.mu.Lock()
	f.engine.state.Account = "b"
	f.engine.mu.Unlock()
	if p, ok, e := s.CachedArtistAlbumPage(ctx, artist, 0); !errors.Is(e, service.ErrLibraryNotConnected) || ok || p.ArtistURI != "" {
		t.Fatalf("identity page: %+v %v %v", p, ok, e)
	}
	if p, e := s.Get(ctx, music.ALBUM, album, music.Query{Policy: music.LocalOnly}); !errors.Is(e, service.ErrLibraryNotConnected) || p.Value != nil {
		t.Fatalf("identity album: %+v %v", p, e)
	}
}
