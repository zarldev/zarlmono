package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSourceCorruptBodyPreservesRateLimitAndDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := fixtureDB(t, path)
	ctx := t.Context()
	uri := "spotify:track:0123456789012345678901"
	deadline := time.Now().Add(time.Hour)
	if err := s.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: deadline}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE lyrics_source_cache SET document=?,success_checked_at=? WHERE account=? AND track_uri=? AND source='lrclib'`, []byte("{bad"), time.Now().UnixMilli(), "a", uri); err != nil {
		t.Fatal(err)
	}
	r, found, err := s.GetSourceLyrics(ctx, "a", uri, "lrclib")
	if err != nil || !found || r.Status != 429 || !r.CheckedAt.IsZero() || r.RetryAt.Before(deadline.Add(-time.Millisecond)) {
		t.Fatalf("repair: %+v %v %v", r, found, err)
	}
	if err := s.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	r, _, err = s.GetSourceLyrics(ctx, "a", uri, "lrclib")
	if err != nil || r.Status != 429 || r.RetryAt.Before(deadline.Add(-time.Millisecond)) {
		t.Fatalf("shortened: %+v %v", r, err)
	}
	doc := music.Lyrics{TrackURI: uri, Source: "lrclib", Instrumental: true}
	if err := s.PutSourceLyrics(ctx, "a", uri, "lrclib", library.LyricsRecord{Outcome: "success", Document: doc, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r, _, err = s.GetSourceLyrics(ctx, "a", uri, "lrclib")
	if err != nil || r.Outcome != "success" || !r.Document.Instrumental {
		t.Fatalf("success: %+v %v", r, err)
	}
	if _, found, err := s.GetSourceLyrics(ctx, "b", uri, "lrclib"); err != nil || found {
		t.Fatalf("account leak: %v %v", found, err)
	}
}
