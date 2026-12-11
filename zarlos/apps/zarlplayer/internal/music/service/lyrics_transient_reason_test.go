package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestStoredTransientLyricsReasonRemainsTruthful(t *testing.T) {
	for _, tc := range []struct{ kind, category string }{{"timeout", "timeout"}, {"request", "transport"}, {"", "transient"}} {
		t.Run(tc.category, func(t *testing.T) {
			s, store, native := newMigrationLyricsFixture(t)
			native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
			f := &migrationFallback{}
			s.EnableLyricsFallback(f)
			retry := time.Now().Add(time.Minute)
			if err := store.PutLyrics(t.Context(), "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(5 * time.Minute)}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "transient", FailureKind: tc.kind, RetryAt: retry}); err != nil {
				t.Fatal(err)
			}
			r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{Policy: music.LocalOnly})
			if err != nil {
				t.Fatal(err)
			}
			c := r.Value.(music.LyricsDetails).LyricsComponent
			if c.Problem == nil || c.Problem.Category != tc.category || c.Problem.HTTPStatus != 0 || c.Problem.RetryAt.UnixMilli() != retry.UnixMilli() || native.count() != 0 || f.count() != 0 {
				t.Fatalf("stored failure lost meaning: %+v %+v", c, c.Problem)
			}
			stored, found, err := store.GetSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib")
			if err != nil || !found || stored.FailureKind != tc.kind || stored.Outcome != "transient" {
				t.Fatalf("durable reason: %+v found=%v err=%v", stored, found, err)
			}
		})
	}
}

func TestLyricsSourceProblemNeverBorrowsAnotherSourceDeadline(t *testing.T) {
	s, store, _ := newMigrationLyricsFixture(t)
	s.EnableLyricsFallback(&migrationFallback{})
	nativeRetry, fallbackRetry := time.Now().Add(time.Minute), time.Now().Add(10*time.Minute)
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: nativeRetry}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: fallbackRetry}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	c := r.Value.(music.LyricsDetails).LyricsComponent
	if c.RetryAt.UnixMilli() != nativeRetry.UnixMilli() || c.Problem == nil || c.Problem.Provenance != "lrclib" || c.Problem.RetryAt.UnixMilli() != fallbackRetry.UnixMilli() {
		t.Fatalf("source deadlines conflated: %+v %+v", c, c.Problem)
	}
}
