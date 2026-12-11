package service_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

// alternativeEngine has no Spotify wire, OAuth or Spotify-shaped IDs.
type alternativeEngine struct{ *fixtureEngine }

func (*alternativeEngine) ProviderID() string { return "alternative" }

func (*alternativeEngine) Identify(kind music.Kind, id string) (music.Ref, error) {
	return music.Ref{Provider: "alternative", Kind: kind, ID: id}.Canonical()
}
func (*alternativeEngine) Resolve(_ context.Context, id string) (music.Playlist, error) {
	return music.Playlist{ID: id, Tracks: []music.Track{{URI: id, Title: "Different provider", Artist: "Other artist", DurationMS: 23000}}}, nil
}

func TestAlternateProviderMetadataPlayAndCachedLyrics(t *testing.T) {
	testContext := t.Context()
	ctx := testContext
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	engine := &alternativeEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "other-account", Volume: 50}}}
	s := service.New(ctx, store, engine, dir, "other-account")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	uri := "alternative:track:one"
	result, err := s.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata})
	if err != nil {
		t.Fatal(err)
	}
	details, ok := result.Value.(music.TrackDetails)
	if !ok || details.Track.URI != uri || details.Track.Title != "Different provider" {
		t.Fatalf("alternate metadata: %+v", result)
	}
	if err := store.PutLyrics(ctx, "other-account", uri, library.LyricsRecord{Document: music.Lyrics{TrackURI: uri, Source: "alternative", Lines: []music.LyricLine{{Text: "cached"}}}, CheckedAt: time.Now(), Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	lyricResult, err := s.Get(ctx, music.LYRICS, uri, music.Query{Policy: music.LocalOnly, Parts: music.LyricsPart})
	if err != nil {
		t.Fatal(err)
	}
	lyrics, ok := lyricResult.Value.(music.LyricsDetails)
	if !ok || lyrics.Document.Lines[0].Text != "cached" {
		t.Fatalf("alternate lyrics: %+v", lyricResult)
	}
	state, err := s.PlayEntity(ctx, music.TRACK, uri, music.PlayOptions{})
	if err != nil || !state.Playing || state.Track.URI != uri {
		t.Fatalf("alternate playback: %+v %v", state, err)
	}
}
