package service_test

import (
	"bytes"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSelectedEntityArtworkProjection(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	ctx := testContext
	png := testArtworkPNG(t)
	var calls atomic.Int32
	configureArtworkMigration(t, s.Service, t.TempDir(), artworkTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: ioCloser{bytes.NewReader(png)}, Header: make(http.Header)}, nil
	}))
	albumURL := "https://i.scdn.co/image/selected-album"
	album := externalAlbumFixture()
	album.ImageURL, album.FetchedAt, album.NextCheck = albumURL, time.Now(), time.Now().Add(time.Hour)
	album.Tracks[0].ImageURL = albumURL
	if err := s.store.Put(ctx, "a", album); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PutTrackMetadata(ctx, "a", album.Tracks, time.Now()); err != nil {
		t.Fatal(err)
	}
	artistID := "spotify:artist:0123456789ABCDEFGHIJKL"
	artistURL := "https://i.scdn.co/image/selected-artist"
	if err := s.store.PutSavedCatalog(ctx, "a", "artists", []music.SavedItem{{ID: artistID, Name: "Selected artist", ImageURL: artistURL}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	playlistID := "spotify:playlist:0123456789ABCDEFGHIJKL"
	playlistURL := "https://i.scdn.co/image/selected-playlist"
	if err := s.store.PutCatalog(ctx, "a", []music.Playlist{{ID: playlistID, Name: "Indexed playlist", ImageURL: playlistURL}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.store.Put(ctx, "a", music.Playlist{ID: playlistID, Name: "Indexed playlist", Tracks: []music.Track{{URI: "spotify:track:ABCDEFGHIJKLMNOPQRSTUV", Title: "Context track", ImageURL: playlistURL}}, FetchedAt: time.Now(), NextCheck: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		kind    music.Kind
		id, url string
		policy  music.ReadPolicy
	}{
		{music.ALBUM, externalAlbum, albumURL, music.PreferLocal},
		{music.ARTIST, artistID, artistURL, music.PreferLocal},
		{music.PLAYLIST, playlistID, playlistURL, music.PreferLocal},
	}
	for i, tc := range cases {
		q := music.Query{Policy: tc.policy, Parts: music.Metadata | music.ArtworkPart}
		r, err := s.Get(ctx, tc.kind, tc.id, q)
		if err != nil || r.Value == nil || r.Artwork == nil || r.Artwork.Ref.ID != tc.url || r.Artwork.State != music.Ready || r.Artwork.Asset == nil || !bytes.Equal(r.Artwork.Asset.PNG, png) || r.State.Parts&music.ArtworkPart == 0 {
			t.Fatalf("%s projection: %+v %v", tc.kind, r, err)
		}
		if tc.kind == music.ARTIST && r.Value.(music.ArtistDetails).Artist.ImageURL != artistURL {
			t.Fatal("artist metadata omitted image")
		}
		if tc.kind == music.PLAYLIST && r.Value.(music.PlaylistDetails).Playlist.Name != "Indexed playlist" {
			t.Fatal("index-only playlist lost metadata")
		}
		r.Artwork.Asset.PNG[0] ^= 0xff
		if i < 2 && calls.Load() != int32(i+1) {
			t.Fatalf("unexpected CDN calls: %d", calls.Load())
		}
		again, err := s.Get(ctx, tc.kind, tc.id, q)
		if err != nil || again.Artwork == nil || !bytes.Equal(again.Artwork.Asset.PNG, png) {
			t.Fatalf("projection isolation: %+v %v", again, err)
		}
	}
}

func TestSelectedEntityUnknownArtworkDoesNotGuess(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	ctx := testContext
	id := "spotify:playlist:0123456789ABCDEFGHIJKL"
	if err := s.store.PutCatalog(ctx, "a", []music.Playlist{{ID: id, Name: "No cover"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, music.PLAYLIST, id, music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.ArtworkPart})
	if err != nil || r.Artwork == nil || r.Artwork.State != music.Unavailable || r.Artwork.Ref.ID != "" || r.Artwork.Problem == nil || r.Artwork.Problem.Category != "notfound" || r.State.Parts&music.ArtworkPart == 0 {
		t.Fatalf("unknown artwork: %+v %v", r, err)
	}
}
