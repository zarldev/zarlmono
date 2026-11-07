package service_test

import (
	"bytes"
	"errors"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	demoprovider "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/demo"
)

func TestDemoArtworkBoundary(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	store, err := library.Open(filepath.Join(t.TempDir(), "demo.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	demo := demoprovider.NewDemo()
	s := service.New(ctx, store, demo, t.TempDir(), "demo")
	defer s.Close()
	// Local-only retrieval must never reach an HTTP provider.
	for _, id := range []string{"demo", "demo://fixture", "demo://cover"} {
		r, err := s.Get(ctx, music.ARTWORK, id, music.Query{Policy: music.LocalOnly, Parts: music.ArtworkPart})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		art := r.Value.(music.Artwork)
		cfg, err := png.DecodeConfig(bytes.NewReader(art.PNG))
		if err != nil || cfg.Width != 32 || cfg.Height != 32 || art.ID != id {
			t.Fatalf("%s: %+v %v", id, art, err)
		}
		art.PNG[0] = 0
		again, err := s.Get(ctx, music.ARTWORK, id, music.Query{})
		if err != nil || again.Value.(music.Artwork).PNG[0] == 0 {
			t.Fatalf("fixture bytes shared: %v", err)
		}
	}
	for _, id := range []string{"demo://arbitrary", "demo://", "https://example.com/image"} {
		if _, err := s.Get(ctx, music.ARTWORK, id, music.Query{Policy: music.LocalOnly}); !errors.Is(err, music.ErrInvalidRef) && id != "https://example.com/image" {
			t.Fatalf("accepted %q: %v", id, err)
		}
	}
	live := service.New(ctx, store, &fixtureEngine{state: music.Playback{Ready: true, Account: "demo"}}, t.TempDir(), "demo")
	defer live.Close()
	for _, id := range []string{"demo", "demo://fixture", "demo://cover"} {
		if _, err := live.Get(ctx, music.ARTWORK, id, music.Query{}); !errors.Is(err, music.ErrInvalidRef) {
			t.Fatalf("live accepted %q: %v", id, err)
		}
	}
}

func TestDemoTypedResources(t *testing.T) {
	testContext := t.Context()
	d := demoprovider.NewDemo()
	ctx := testContext
	tracks := d.Fixtures()[0].Tracks
	lyrics, err := d.Get(ctx, music.LYRICS, tracks[0].URI, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	l, ok := lyrics.Value.(music.LyricsDetails)
	if !ok || l.State != music.Unavailable || l.Source != "" {
		t.Fatalf("lyrics: %+v", lyrics)
	}
	refs := []music.Ref{{Kind: music.TRACK, ID: tracks[0].URI}, {Kind: music.TRACK, ID: tracks[1].URI}, {Kind: music.TRACK, ID: tracks[0].URI}}
	state, err := d.PlayEntity(ctx, music.TRACK, tracks[0].URI, music.PlayOptions{Context: refs, Index: 2})
	if err != nil || state.Track.URI != tracks[0].URI || state.Details == nil || state.Details.Track.URI != tracks[0].URI {
		t.Fatalf("play: %+v %v", state, err)
	}
	if _, err := d.PlayEntity(ctx, music.TRACK, tracks[0].URI, music.PlayOptions{Context: refs, Index: 1}); !errors.Is(err, music.ErrInvalidRef) {
		t.Fatalf("mismatched context: %v", err)
	}
	if _, err := d.PlayEntity(ctx, music.TRACK, "spotify:track:0123456789ABCDEFGHIJKL", music.PlayOptions{}); !errors.Is(err, music.ErrInvalidRef) {
		t.Fatalf("non-fixture: %v", err)
	}
}
