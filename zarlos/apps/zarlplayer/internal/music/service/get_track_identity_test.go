package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestGetTrackKeepsLatestLyricsCooldown(t *testing.T) {
	s := newServiceFixture(t)
	s.EnableLyricsFallback(readFixtureLyricsFallback{})
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	if err := s.store.PutTrackMetadata(ctx, "a", []music.Track{{URI: uri, Title: "Known"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	first := time.Now().Add(time.Hour)
	later := first.Add(time.Hour)
	if err := s.store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: later}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: first}); err != nil {
		t.Fatal(err)
	}
	result, err := s.Get(ctx, music.TRACK, uri, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	lyrics := result.Value.(music.TrackDetails).Lyrics
	if lyrics.State != music.Unavailable || lyrics.Problem == nil || lyrics.Problem.HTTPStatus != 503 || !lyrics.RetryAt.Equal(first.Truncate(time.Millisecond)) {
		t.Fatalf("lost chosen fallback cooldown: %+v", lyrics)
	}
	native, _, err := s.store.GetLyrics(ctx, "a", uri)
	if err != nil || native.Status != 403 || !native.RetryAt.Equal(later.Truncate(time.Millisecond)) {
		t.Fatalf("native cooldown not independent: %+v %v", native, err)
	}
}
