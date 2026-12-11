package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsOffsetPreferenceIsIndependent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	for _, tc := range []struct {
		account, source string
		offset          int64
	}{{"alice", "spotify", 5000}, {"alice", "lrclib", -5000}, {"bob", "spotify", 0}} {
		if err := s.PutLyricsOffset(ctx, tc.account, uri, tc.source, tc.offset); err != nil {
			t.Fatal(err)
		}
	}
	doc := music.Lyrics{TrackURI: uri, Source: "spotify", Lines: []music.LyricLine{{Text: "line"}}}
	if err := s.PutLyrics(ctx, "alice", uri, library.LyricsRecord{Document: doc, Outcome: "success", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutLyricsOffset(ctx, "alice", uri, "spotify", 0); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []int64{-5001, 5001} {
		if s.PutLyricsOffset(ctx, "alice", uri, "spotify", bad) == nil {
			t.Fatal("accepted offset", bad)
		}
	}
	for _, identity := range [][3]string{{"", "x", "spotify"}, {"alice", "x\n", "spotify"}, {"alice", uri, "\x00"}} {
		if s.PutLyricsOffset(ctx, identity[0], identity[1], identity[2], 1) == nil {
			t.Fatal("accepted identity")
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		account, source string
		offset          int64
	}{{"alice", "spotify", 0}, {"alice", "lrclib", -5000}, {"bob", "spotify", 0}} {
		got, set, err := s.GetLyricsOffset(ctx, tc.account, uri, tc.source)
		if err != nil || !set || got != tc.offset {
			t.Fatalf("%+v: %d %v %v", tc, got, set, err)
		}
	}
	if got, set, err := s.GetLyricsOffset(ctx, "bob", uri, "lrclib"); err != nil || set || got != 0 {
		t.Fatalf("unexpected preference: %d %v %v", got, set, err)
	}
	if err := s.PutLyrics(ctx, "alice", uri, library.LyricsRecord{Document: doc, Outcome: "success", CheckedAt: time.Now().Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if got, set, err := s.GetLyricsOffset(ctx, "alice", uri, "spotify"); err != nil || !set || got != 0 {
		t.Fatalf("provider overwrite: %d %v %v", got, set, err)
	}
}
