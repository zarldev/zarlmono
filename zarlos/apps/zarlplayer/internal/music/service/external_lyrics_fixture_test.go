package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const offsetLyricsURI = "spotify:track:0123456789ABCDEFGHIJKL"

func newOffsetLyricsFixture(t *testing.T) *serviceFixture {
	t.Helper()
	f := newServiceFixture(t)
	doc := music.Lyrics{TrackURI: offsetLyricsURI, Source: "spotify", Lines: []music.LyricLine{{StartMS: 500, Text: "line"}}}
	if err := f.store.PutLyrics(t.Context(), "a", offsetLyricsURI, library.LyricsRecord{Document: doc, Outcome: "success", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return f
}

// lyricsFixtureEngine supplies the optional native lyrics read capability.
type lyricsFixtureEngine struct {
	*fixtureEngine
	response music.Lyrics
	failure  error
	reads    int
}

func (e *lyricsFixtureEngine) Lyrics(_ context.Context, _ string) (music.Lyrics, error) {
	e.reads++
	return e.response, e.failure
}
