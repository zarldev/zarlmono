package library_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsDurableAndPreservesSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	uri := "spotify:track:0123456789012345678901"
	checked := time.Now().Add(-25 * time.Hour).Truncate(time.Millisecond)
	doc := music.Lyrics{TrackURI: uri, Synced: true, Language: "ja", Provider: "native", Cached: true, RefreshError: "secret", Lines: []music.LyricLine{{StartMS: 7, EndMS: 15, Text: "漢字"}}}
	if err := s.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: doc, CheckedAt: checked, Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	retry := time.Now().Add(2 * time.Minute).Truncate(time.Millisecond)
	if err := s.PutLyrics(ctx, "a", uri, library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: retry}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, found, err := s.GetLyrics(ctx, "a", uri)
	if err != nil || !found || got.Outcome != "http" || got.Status != 429 || !got.CheckedAt.Equal(checked) || !got.RetryAt.Equal(retry) || got.Document.Lines[0].Text != "漢字" || got.Document.Cached || got.Document.RefreshError != "" {
		t.Fatalf("reopened: %+v %v %v", got, found, err)
	}
	_, found, err = s.GetLyrics(ctx, "b", uri)
	if err != nil || found {
		t.Fatalf("account isolation: %v %v", found, err)
	}
	if err := s.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: strings.Repeat("a", 2<<20)}}}, Outcome: "success"}); err == nil {
		t.Fatal("oversized document accepted")
	}
	if err := s.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: music.Lyrics{TrackURI: "wrong"}, Outcome: "success"}); err == nil {
		t.Fatal("wrong URI accepted")
	}
}
