package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSourceLyricsAndConsentIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	uri := "spotify:track:0123456789012345678901"
	if allow, found, err := s.LyricsFallbackSetting(ctx, "a"); err != nil || found || allow {
		t.Fatalf("unset: %v %v %v", allow, found, err)
	}
	if err := s.SetLyricsFallbackSetting(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	doc := music.Lyrics{TrackURI: uri, Source: "lrclib", Instrumental: true}
	if err := s.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Document: doc, Outcome: "success", CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Minute)}); err != nil {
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
	if allow, found, err := s.LyricsFallbackSetting(ctx, "a"); err != nil || !found || !allow {
		t.Fatalf("grant: %v %v %v", allow, found, err)
	}
	if allow, found, err := s.LyricsFallbackSetting(ctx, "b"); err != nil || found || allow {
		t.Fatalf("other grant: %v %v %v", allow, found, err)
	}
	r, found, err := s.GetSourceLyrics(ctx, "a", uri, "lrclib")
	if err != nil || !found || !r.Document.Instrumental || r.Status != 503 {
		t.Fatalf("source: %+v %v %v", r, found, err)
	}
	if _, found, err := s.GetSourceLyrics(ctx, "b", uri, "lrclib"); err != nil || found {
		t.Fatalf("other source: %v %v", found, err)
	}
	if _, found, err := s.GetLyrics(ctx, "a", uri); err != nil || found {
		t.Fatalf("native isolation: %v %v", found, err)
	}
	if err := s.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Document: music.Lyrics{TrackURI: "wrong", Source: "lrclib", Instrumental: true}, Outcome: "success"}); err == nil {
		t.Fatal("accepted wrong URI")
	}
}
