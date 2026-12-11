package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestVerifiedArtworkReferenceSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uri := "spotify:track:reference"
	old := time.Now().Add(-time.Hour).UTC().Truncate(time.Millisecond)
	added := old.Add(-time.Hour)
	p := music.Playlist{ID: "playlist", Name: "Playlist", Version: "v1", FetchedAt: old, NextCheck: old.Add(7 * 24 * time.Hour), Tracks: []music.Track{{URI: uri, ImageURL: "small", AddedAt: added}}}
	if err := store.Put(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "b", p); err != nil {
		t.Fatal(err)
	}
	verified := old.Add(time.Minute)
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, ImageURL: "large"}}, verified); err != nil {
		t.Fatal(err)
	}
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, ImageURL: "stale"}}, old); err != nil {
		t.Fatal(err)
	}
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri}}, verified.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	got, err := store.Get(ctx, "a", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tracks[0].ImageURL != "large" || !got.Tracks[0].AddedAt.Equal(added) || got.Version != p.Version || !got.FetchedAt.Equal(old) || !got.NextCheck.Equal(p.NextCheck) {
		t.Fatalf("playlist changed beyond image: %+v", got)
	}
	other, err := store.Get(ctx, "b", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if other.Tracks[0].ImageURL != "small" {
		t.Fatalf("cross-account artwork: %+v", other)
	}
	metadata, err := store.GetTrackMetadata(ctx, "a", []string{uri})
	if err != nil {
		t.Fatal(err)
	}
	if metadata[uri].Track.ImageURL != "" {
		t.Fatalf("verified empty image should not replace nonempty playlist reference: %+v", metadata[uri])
	}
}
