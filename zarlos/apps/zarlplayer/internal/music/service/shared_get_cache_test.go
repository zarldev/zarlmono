package service_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSharedGetMemoAlbumProjectionAndTrackIsolation(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	p := externalAlbumFixture()
	p.FetchedAt, p.NextCheck = time.Now(), time.Now().Add(time.Hour)
	if err := f.store.Put(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	full, err := f.Get(ctx, music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil || full.State.Layer != music.Local {
		t.Fatalf("first album: %+v %v", full, err)
	}
	preview, err := f.Get(ctx, music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata})
	if err != nil || preview.State.Layer != music.Memory {
		t.Fatalf("projection: %+v %v", preview, err)
	}
	preview.Value.(music.Album).Tracks[0].Title = "changed"
	again, err := f.Get(ctx, music.ALBUM, externalAlbum, music.Query{Parts: music.Tracks})
	if err != nil || again.State.Layer != music.Memory || again.Value.(music.Album).Tracks[0].Title == "changed" {
		t.Fatalf("album clone: %+v %v", again, err)
	}
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	track := music.Track{URI: uri, Title: "Known", Artists: []music.Artist{{Name: "Original"}}}
	if err := f.store.PutTrackMetadata(ctx, "a", []music.Track{track}, time.Now()); err != nil {
		t.Fatal(err)
	}
	q := music.Query{Policy: music.LocalOnly, Parts: music.Metadata}
	first, err := f.Get(ctx, music.TRACK, uri, q)
	if err != nil || first.State.Layer != music.Local {
		t.Fatalf("first track: %+v %v", first, err)
	}
	d := first.Value.(music.TrackDetails)
	d.Track.Artists[0].Name = "mutated"
	d.Artists[0].Name = "mutated"
	second, err := f.Get(ctx, music.TRACK, uri, q)
	if err != nil || second.State.Layer != music.Memory || second.Value.(music.TrackDetails).Track.Artists[0].Name != "Original" || second.Value.(music.TrackDetails).Artists[0].Name != "Original" {
		t.Fatalf("track memo: %+v %v", second, err)
	}
}

func TestSharedGetMemoBoundsAndDeepCopy(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	id := "spotify:artist:0123456789012345678901"
	item := music.SavedItem{ID: id, Name: "Original", ArtistIDs: []string{"one"}}
	for _, kind := range []string{"artists", "albums"} {
		items := []music.SavedItem(nil)
		if kind == "artists" {
			items = []music.SavedItem{item}
		}
		if err := f.store.PutSavedCatalog(ctx, "a", kind, items, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	q := music.Query{Parts: music.Metadata}
	first, err := f.Get(ctx, music.COLLECTION, "saved", q)
	if err != nil {
		t.Fatal(err)
	}
	item.ArtistIDs[0] = "changed"
	artists := first.Value.(music.CollectionDetails).Collections.Artists
	if len(artists) != 1 || artists[0].ArtistIDs[0] != "one" {
		t.Fatalf("stored alias: %+v", first)
	}
	artists[0].ArtistIDs[0] = "changed"
	second, err := f.Get(ctx, music.COLLECTION, "saved", q)
	if err != nil || second.Value.(music.CollectionDetails).Collections.Artists[0].ArtistIDs[0] != "one" {
		t.Fatalf("returned alias: %+v %v", second, err)
	}
	// A distinct service/account must not receive this collection's cached result.
	other := newServiceFixture(t)
	separate, err := other.Get(ctx, music.COLLECTION, "saved", q)
	if err != nil {
		t.Fatal(err)
	}
	if len(separate.Value.(music.CollectionDetails).Collections.Artists) != 0 {
		t.Fatalf("collection leaked across fixtures: %+v", separate)
	}
	// More independent public reads than the bounded memo can retain must evict
	// old projections while retaining recently read results.
	albumQuery := music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.Tracks}
	for i := range 100 {
		album := externalAlbumFixture()
		album.ID = fmt.Sprintf("spotify:album:%022d", i)
		album.FetchedAt, album.NextCheck = time.Now(), time.Now().Add(time.Hour)
		if err := f.store.Put(ctx, "a", album); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Get(ctx, music.ALBUM, album.ID, albumQuery); err != nil {
			t.Fatal(err)
		}
	}
	oldest, err := f.Get(ctx, music.ALBUM, fmt.Sprintf("spotify:album:%022d", 0), albumQuery)
	if err != nil || oldest.State.Layer != music.Local {
		t.Fatalf("old projection was not evicted: %+v %v", oldest, err)
	}
	latest, err := f.Get(ctx, music.ALBUM, fmt.Sprintf("spotify:album:%022d", 99), albumQuery)
	if err != nil || latest.State.Layer != music.Memory {
		t.Fatalf("recent projection was not retained: %+v %v", latest, err)
	}
}
