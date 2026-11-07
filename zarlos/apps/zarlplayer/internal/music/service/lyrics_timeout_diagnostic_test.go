package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestColdNative403ThenFallbackTimeoutUsesFallbackDeadline(t *testing.T) {
	s, store, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{}, music.LyricsHTTPError{Status: 403})
	f := &migrationFallback{failure: context.DeadlineExceeded}
	s.EnableLyricsFallback(f)
	before := time.Now()
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Value.(music.LyricsDetails).LyricsComponent
	n, _, err := store.GetLyrics(t.Context(), "a", migratedLyricsA)
	if err != nil {
		t.Fatal(err)
	}
	fallback, found, err := store.GetSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib")
	if err != nil {
		t.Fatal(err)
	}
	if native.count() != 1 || f.count() != 1 || !found || fallback.Outcome != "transient" || fallback.FailureKind != "timeout" || fallback.Status != 0 || c.State != music.Unavailable || c.Source != "lrclib" || c.Problem == nil || c.Problem.Category != "timeout" || c.Problem.HTTPStatus != 0 {
		t.Fatalf("timeout attribution: %+v problem=%+v fallback=%+v native=%d calls=%d", c, c.Problem, fallback, native.count(), f.count())
	}
	if c.RetryAt.UnixMilli() != fallback.RetryAt.UnixMilli() || c.Problem.RetryAt.UnixMilli() != fallback.RetryAt.UnixMilli() || fallback.RetryAt.Before(before.Add(50*time.Second)) || fallback.RetryAt.After(time.Now().Add(70*time.Second)) || !n.RetryAt.After(fallback.RetryAt.Add(3*time.Minute)) {
		t.Fatalf("source deadline: component=%s problem=%s fallback=%s native=%s", c.RetryAt, c.Problem.RetryAt, fallback.RetryAt, n.RetryAt)
	}
	assertTimeoutLog := func() {
		t.Helper()
		logs, err := s.Get(t.Context(), music.LOGS, "runtime", music.Query{Policy: music.LocalOnly})
		if err != nil {
			t.Fatal(err)
		}
		entries := logs.Value.(music.LogDetails).Entries
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			if e.Operation == "get lyrics" && e.Level == "warning" {
				if e.Component != "lrclib" || e.Message != "fallback request timed out; no cached lyrics" || e.HTTPStatus != 0 || e.RetryAt.UnixMilli() != fallback.RetryAt.UnixMilli() {
					t.Fatalf("timeout diagnostic: %+v", e)
				}
				return
			}
		}
		t.Fatal("missing fallback timeout diagnostic")
	}
	assertTimeoutLog()
	if _, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{}); err != nil {
		t.Fatal(err)
	}
	if native.count() != 1 || f.count() != 1 {
		t.Fatal("cached timeout retried a provider")
	}
	local, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	lc := local.Value.(music.LyricsDetails).LyricsComponent
	if lc.Problem == nil || lc.Problem.Category != "timeout" || lc.RetryAt.UnixMilli() != fallback.RetryAt.UnixMilli() || native.count() != 1 || f.count() != 1 {
		t.Fatal("durable timeout lost reason/deadline or requested provider")
	}
}
