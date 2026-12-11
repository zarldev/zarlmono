package service_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestLyricsLocalFirstAcrossRestartAndRevocation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "lyrics.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	newEngine := func() *migrationLyricsEngine {
		return &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Track: music.Track{URI: migratedLyricsA, Title: "Title", Artist: "Artist", DurationMS: 120000}}}, failure: &music.LyricsHTTPError{Status: 403}}
	}
	engine := newEngine()
	s := service.New(ctx, store, engine, dir, "a")
	f := &migrationFallback{value: music.Lyrics{TrackURI: migratedLyricsA, Provider: "LRCLIB", Lines: []music.LyricLine{{Text: "words"}}}}
	s.EnableLyricsFallback(f)
	if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	first, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || first.Source != "lrclib" || first.Cached || engine.count() != 1 || f.count() != 1 {
		t.Fatalf("initial: %+v err=%v native=%d fallback=%d", first, err, engine.count(), f.count())
	}
	// Expire the native 403; the fallback document retains its own lifetime.
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	engine = newEngine()
	s = service.New(ctx, store, engine, dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	f = &migrationFallback{failure: errors.New("unexpected fallback network request")}
	s.EnableLyricsFallback(f)
	for range 2 {
		got, err := s.Lyrics(ctx, migratedLyricsA)
		if err != nil || !got.Cached || got.Source != "lrclib" || got.Provider != "LRCLIB" || got.Lines[0].Text != "words" || engine.count() != 0 || f.count() != 0 {
			t.Fatalf("restart local read: %+v err=%v native=%d fallback=%d", got, err, engine.count(), f.count())
		}
	}
	if err := s.SetLyricsFallbackConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Lyrics(ctx, migratedLyricsA); got.Source == "lrclib" || engine.count() != 1 || f.count() != 0 {
		t.Fatalf("revoked: %+v err=%v native=%d fallback=%d", got, err, engine.count(), f.count())
	}
}

func TestLyricsLocalFirstNativePositiveWins(t *testing.T) {
	ctx := t.Context()
	s, store, engine := newMigrationLyricsFixture(t)
	s.EnableLyricsFallback(&migrationFallback{})
	if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	fallback := music.Lyrics{TrackURI: migratedLyricsA, Source: "lrclib", Provider: "LRCLIB", Lines: []music.LyricLine{{Text: "fallback"}}}
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Document: fallback, Outcome: "success", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	native := music.Lyrics{TrackURI: migratedLyricsA, Provider: "Native", Lines: []music.LyricLine{{Text: "native"}}}
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Document: native, Outcome: "success", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || got.Source != "spotify" || !got.Cached || got.Provider != "Native" || got.Lines[0].Text != "native" || engine.count() != 0 {
		t.Fatalf("native precedence: %+v err=%v calls=%d", got, err, engine.count())
	}
}
