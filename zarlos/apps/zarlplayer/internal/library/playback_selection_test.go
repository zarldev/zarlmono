package library_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPlaybackSelectionAccountReopenMonotonicAndCopy(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.sqlite")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	other := "spotify:track:0123456789ABCDEFGHIJKM"
	artist := "spotify:artist:0123456789ABCDEFGHIJKL"
	stamp := time.Now().UTC()
	tracks := []music.Track{{URI: uri, Title: "first", Artists: []music.Artist{{URI: artist, Name: "Artist"}}, AddedAt: stamp, Released: "2024", ImageURL: "https://example.org/image"}, {URI: other}, {URI: uri, Title: "duplicate"}}
	p := music.PlaybackSelection{TrackURI: uri, ContextID: "playlist", ContextName: "Name", Tracks: tracks, Index: 2, PlayedAt: stamp}
	if err = s.PutPlaybackSelection(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	tracks[0].Artists[0].Name = "changed"
	if err = s.PutPlaybackSelection(ctx, "a", music.PlaybackSelection{TrackURI: other, Tracks: []music.Track{{URI: other}}, Index: 0, PlayedAt: stamp.Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.GetPlaybackSelection(ctx, "b"); err != nil || found {
		t.Fatalf("other account: %v %v", found, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, found, err := s.GetPlaybackSelection(ctx, "a")
	if err != nil || !found || got.Index != 2 || got.TrackURI != uri || got.Tracks[0].Artists[0].Name != "Artist" || !got.Tracks[0].AddedAt.Equal(stamp) || got.Tracks[0].Released != "2024" || got.Tracks[0].ImageURL != "https://example.org/image" {
		t.Fatalf("reopen: %+v %v %v", got, found, err)
	}
	got.Tracks[0].Artists[0].Name = "mutated"
	again, _, err := s.GetPlaybackSelection(ctx, "a")
	if err != nil || again.Tracks[0].Artists[0].Name != "Artist" {
		t.Fatalf("aliased: %+v %v", again, err)
	}
	p.Index = 1
	if err = s.PutPlaybackSelection(ctx, "a", p); !errors.Is(err, library.ErrInvalidPlaybackSelection) {
		t.Fatalf("mismatched duplicate: %v", err)
	}
	again, _, _ = s.GetPlaybackSelection(ctx, "a")
	if again.Index != 2 {
		t.Fatalf("invalid write modified row: %+v", again)
	}
}

func TestPlaybackSelectionLimitsAndMissing(t *testing.T) {
	s, err := library.Open(filepath.Join(t.TempDir(), "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if _, found, err := s.GetPlaybackSelection(ctx, "a"); err != nil || found {
		t.Fatalf("fresh: %v %v", found, err)
	}
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	p := music.PlaybackSelection{TrackURI: uri, Index: 0, Tracks: []music.Track{{URI: uri}}, PlayedAt: time.Now().UTC()}
	for _, tc := range []struct {
		name   string
		change func(*music.PlaybackSelection)
	}{
		{"empty account", func(*music.PlaybackSelection) {}},
		{"long string", func(p *music.PlaybackSelection) { p.Tracks[0].Title = strings.Repeat("x", 4097) }},
		{"too many tracks", func(p *music.PlaybackSelection) { p.Tracks = make([]music.Track, 1001) }},
		{"invalid native", func(p *music.PlaybackSelection) { p.Tracks[0].URI = "invalid" }},
		{"too large", func(p *music.PlaybackSelection) {
			p.Tracks = make([]music.Track, 1000)
			for i := range p.Tracks {
				p.Tracks[i].URI = uri
				p.Tracks[i].Title = strings.Repeat("x", 2100)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := p.Clone()
			tc.change(&q)
			account := "a"
			if tc.name == "empty account" {
				account = ""
			}
			if err := s.PutPlaybackSelection(ctx, account, q); !errors.Is(err, library.ErrInvalidPlaybackSelection) {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
