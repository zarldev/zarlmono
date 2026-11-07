package service_test

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type countingTrackEngine struct {
	*fixtureEngine
	calls atomic.Int32
	track music.Track
}

func (e *countingTrackEngine) Resolve(_ context.Context, _ string) (music.Playlist, error) {
	e.calls.Add(1)
	return music.Playlist{Tracks: []music.Track{e.track}}, nil
}

func TestTrackBoundaryConcurrentMissAndIdentity(t *testing.T) {
	ctx := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "tracks.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	engine := &countingTrackEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, track: music.Track{URI: uri, Title: "actual"}}
	s := service.New(ctx, store, engine, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := s.Get(ctx, music.TRACK, uri, music.Query{})
			if e != nil {
				t.Errorf("Get: %v", e)
				return
			}
			if r.Value.(music.TrackDetails).Track.Title != "actual" {
				t.Errorf("wrong track: %+v", r)
			}
		}()
	}
	wg.Wait()
	if got := engine.calls.Load(); got != 1 {
		t.Fatalf("Resolve calls = %d, want 1", got)
	}
}

func TestLyricsBoundarySourceIsolationAndAge(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	old := time.Now().Add(-25 * time.Hour)
	doc := music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: "old"}}}
	if err := f.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: doc, CheckedAt: old, Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r, err := f.Get(ctx, music.LYRICS, uri, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Value.(music.LyricsDetails).LyricsComponent
	if c.State != music.Stale || c.Problem == nil || c.Problem.HTTPStatus != 503 || len(c.Document.Lines) != 1 {
		t.Fatalf("stale: %+v %v", c, err)
	}
	fallback := doc
	fallback.Source = "lrclib"
	fallback.Lines = []music.LyricLine{{Text: "fallback"}}
	if err := f.store.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Document: fallback, CheckedAt: time.Now(), Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetLyricsFallbackConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	r, err = f.Get(ctx, music.LYRICS, uri, music.Query{Policy: music.LocalOnly, Parts: music.LyricsPart})
	if err != nil {
		t.Fatal(err)
	}
	c = r.Value.(music.LyricsDetails).LyricsComponent
	if c.Source == "lrclib" {
		t.Fatalf("disabled fallback leaked: %+v %v", c, err)
	}
}
