package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestCanonicalTrackProjectionAcrossContainers(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	album := "spotify:album:0123456789ABCDEFGHIJKM"
	playlist := "spotify:playlist:0123456789ABCDEFGHIJKL"
	oldAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	added := oldAt.Add(-time.Hour)
	old := music.Track{URI: uri, Title: "old", Artist: "old artist", Album: "old album", Label: "old label", Released: "2020", ImageURL: "https://i.scdn.co/image/old", DurationMS: 100, AddedAt: added}
	for _, p := range []music.Playlist{{ID: playlist, Tracks: []music.Track{old, old}, FetchedAt: oldAt, NextCheck: time.Now().Add(time.Hour)}, {ID: album, Tracks: []music.Track{old, old}, FetchedAt: oldAt, NextCheck: time.Now().Add(time.Hour)}} {
		if err := f.store.Put(ctx, "a", p); err != nil {
			t.Fatal(err)
		}
	}
	fresh := music.Track{URI: uri, Title: "new", Artist: "new artist", Artists: []music.Artist{{URI: "spotify:artist:0123456789ABCDEFGHIJKL", Name: "new artist"}}, Album: "new album", AlbumURI: album, Label: "new label", Released: "2025", ImageURL: "https://i.scdn.co/image/new", DurationMS: 200}
	stamp := time.Now().UTC()
	if err := f.store.PutTrackMetadata(ctx, "a", []music.Track{fresh}, stamp); err != nil {
		t.Fatal(err)
	}
	q := music.Query{Parts: music.Metadata | music.Tracks, Policy: music.LocalOnly}
	check := func(kind music.Kind, id, title string, checked time.Time) {
		t.Helper()
		r, err := f.Get(ctx, kind, id, q)
		if err != nil {
			t.Fatal(err)
		}
		var got []music.Track
		switch v := r.Value.(type) {
		case music.Album:
			got = v.Tracks
		case music.PlaylistDetails:
			got = v.Playlist.Tracks
		default:
			t.Fatalf("unexpected %T", r.Value)
		}
		if len(got) != 2 {
			t.Fatalf("%s lost membership: %+v", kind, got)
		}
		for _, track := range got {
			if track.URI != uri || track.Title != title || track.Artist != fresh.Artist || len(track.Artists) != 1 || track.Artists[0].Name != "new artist" || track.Album != fresh.Album || track.AlbumURI != album || track.Label != fresh.Label || track.Released != fresh.Released || track.ImageURL != fresh.ImageURL || track.DurationMS != fresh.DurationMS || !track.AddedAt.Equal(added) || !track.MetadataCheckedAt.Equal(checked) {
				t.Fatalf("%s track: %+v", kind, track)
			}
		}
		if !r.State.VerifiedAt.Equal(oldAt) {
			t.Fatalf("context stamp forged: %+v", r.State)
		}
	}
	check(music.PLAYLIST, playlist, fresh.Title, stamp)
	check(music.ALBUM, album, fresh.Title, stamp)
	trackResult, err := f.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata, Policy: music.LocalOnly})
	if err != nil || trackResult.Value.(music.TrackDetails).Track.Title != fresh.Title {
		t.Fatalf("track object: %+v %v", trackResult, err)
	}
	// A newly opened reader must join durable membership and the newer object,
	// without retaining either container's previous projected result.
	newer := fresh
	newer.Title = "newer"
	newer.MetadataCheckedAt = stamp.Add(time.Second)
	if err := f.store.PutTrackMetadata(ctx, "a", []music.Track{newer}, newer.MetadataCheckedAt); err != nil {
		t.Fatal(err)
	}
	if err := f.Service.Close(); err != nil {
		t.Fatal(err)
	}
	f.Service = service.New(ctx, f.store, f.engine, f.dir, "a")
	t.Cleanup(func() { _ = f.Service.Close() })
	check(music.PLAYLIST, playlist, "newer", newer.MetadataCheckedAt)
	check(music.ALBUM, album, "newer", newer.MetadataCheckedAt)
	// Empty fields in a verified payload must not erase known context values.
	unknown := music.Track{URI: uri, Title: "partial"}
	if err := f.store.PutTrackMetadata(ctx, "a", []music.Track{unknown}, stamp.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.Service.Close(); err != nil {
		t.Fatal(err)
	}
	f.Service = service.New(ctx, f.store, f.engine, f.dir, "a")
	projected, err := f.Get(ctx, music.PLAYLIST, playlist, q)
	if err != nil {
		t.Fatal(err)
	}
	track := projected.Value.(music.PlaylistDetails).Playlist.Tracks[0]
	if track.Title != "partial" || track.Artist != "old artist" || track.Label != "old label" {
		t.Fatalf("partial object: %+v", track)
	}
	other := newServiceFixture(t)
	if err := other.store.Put(ctx, "a", music.Playlist{ID: playlist, Tracks: []music.Track{old}, FetchedAt: oldAt, NextCheck: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	separate, err := other.Get(ctx, music.PLAYLIST, playlist, q)
	if err != nil || separate.Value.(music.PlaylistDetails).Playlist.Tracks[0].Title != "old" {
		t.Fatalf("account leak: %+v %v", separate, err)
	}
}
