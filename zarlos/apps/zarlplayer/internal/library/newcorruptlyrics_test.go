package library_test

import (
	"context"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCorruptLyricsMissAndRepair(t *testing.T) {
	s := testStoreDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	uri := "spotify:track:corruptlyrics"
	for _, body := range []string{`{`, `{"TrackURI":"wrong","Lines":[{"Text":"hi"}]}`, `{"TrackURI":"spotify:track:corruptlyrics","Lines":[]}`, `{"TrackURI":"spotify:track:corruptlyrics","Lines":[{"Text":" "}]}`, `{"TrackURI":"spotify:track:corruptlyrics","Lines":[{"Text":"ok","StartMS":20,"EndMS":10}]}`, string([]byte{0xff})} {
		if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO lyrics_cache(account,track_uri,document,success_checked_at,outcome,http_status,retry_at) VALUES(?,?,?,?,?,?,?)`, "a", uri, []byte(body), time.Now().UnixMilli(), "success", 0, time.Now().Add(24*time.Hour).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		got, found, err := s.GetLyrics(ctx, "a", uri)
		if err != nil || found {
			t.Fatalf("invalid body %q: %+v %v %v", body, got, found, err)
		}
	}
	doc := music.Lyrics{TrackURI: uri, Lines: []music.LyricLine{{Text: "repaired"}}}
	if err := s.PutLyrics(ctx, "a", uri, library.LyricsRecord{Outcome: "success", Document: doc}); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.GetLyrics(ctx, "a", uri)
	if err != nil || !found || got.Document.Lines[0].Text != "repaired" {
		t.Fatalf("repair: %+v %v %v", got, found, err)
	}
}

func TestCorruptLyricsPreservesActiveCooldown(t *testing.T) {
	s := testStoreDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	uri := "spotify:track:cooldown"
	retry := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	for _, tc := range []struct {
		outcome string
		status  int
	}{{"http", 429}, {"http", 403}, {"http", 503}, {"unavailable", 0}} {
		if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO lyrics_cache(account,track_uri,document,success_checked_at,outcome,http_status,retry_at) VALUES(?,?,?,?,?,?,?)`, "a", uri, []byte(`{broken`), time.Now().UnixMilli(), tc.outcome, tc.status, retry.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		got, found, err := s.GetLyrics(ctx, "a", uri)
		if err != nil || !found || got.Outcome != tc.outcome || got.Status != tc.status || !got.RetryAt.Equal(retry) || !got.CheckedAt.IsZero() || got.Document.TrackURI != "" || len(got.Document.Lines) != 0 {
			t.Fatalf("cooldown: %+v %v %v", got, found, err)
		}
		var body []byte
		var checked int64
		if err := s.db.QueryRowContext(ctx, `SELECT document,success_checked_at FROM lyrics_cache WHERE account=? AND track_uri=?`, "a", uri).Scan(&body, &checked); err != nil || len(body) != 0 || checked != 0 {
			t.Fatalf("body not cleared: %q %d %v", body, checked, err)
		}
	}
}
