package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsResolutionLateFallbackAfterNative403(t *testing.T) {
	ctx := t.Context()
	s, store, native := newMigrationLyricsFixture(t)
	retry := time.Now().Add(5 * time.Minute)
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: retry}); err != nil {
		t.Fatal(err)
	}
	before, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if before.Value.(music.LyricsDetails).State != music.Unavailable {
		t.Fatalf("before: %+v", before)
	}
	logs, err := s.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	beforeLogs := len(logs.Value.(music.LogDetails).Entries)
	fallback := &migrationFallback{value: music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{Text: "words"}}}}
	s.EnableLyricsFallback(fallback)
	got, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil || got.Value.(music.LyricsDetails).Source != "lrclib" || fallback.count() != 1 || native.count() != 0 {
		t.Fatalf("late fallback: %+v err=%v fallback=%d native=%d", got, err, fallback.count(), native.count())
	}
	logs, err = s.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	var intermediate, resolved bool
	for _, entry := range logs.Value.(music.LogDetails).Entries[beforeLogs:] {
		if entry.Operation != "get lyrics" {
			continue
		}
		if entry.HTTPStatus == 403 && entry.Level == "error" {
			t.Fatalf("intermediate denial logged as final: %+v", entry)
		}
		if entry.HTTPStatus == 403 && entry.Level == "info" {
			intermediate = true
		}
		if entry.Component == "lrclib" && entry.Message == "lyrics source resolved" {
			resolved = true
		}
	}
	if !intermediate || !resolved {
		t.Fatalf("missing safe source transition: %+v", logs.Value)
	}
	record, _, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || record.RetryAt.Sub(retry) > time.Millisecond || retry.Sub(record.RetryAt) > time.Millisecond {
		t.Fatalf("native deadline changed: %+v %v", record, err)
	}
}

func TestLyricsResolutionMetadataAndDisabled(t *testing.T) {
	ctx := t.Context()
	s, _, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 503})
	fallback := &migrationFallback{value: music.Lyrics{TrackURI: migratedLyricsA, Instrumental: true}}
	s.EnableLyricsFallback(fallback)
	// An unknown track has no usable metadata for the fallback lookup.
	snapshot := native.fixtureEngine
	snapshot.mu.Lock()
	snapshot.state.Track = music.Track{}
	snapshot.mu.Unlock()
	missing, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil || missing.Value.(music.LyricsDetails).Problem.Category != "coverage" || missing.Value.(music.LyricsDetails).Problem.HTTPStatus != 0 || fallback.count() != 0 || native.count() != 1 {
		t.Fatalf("metadata coverage: %+v %v native=%d fallback=%d", missing, err, native.count(), fallback.count())
	}
	if err := s.SetLyricsFallbackConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	disabled, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil || disabled.Value.(music.LyricsDetails).Problem.Category != "disabled" || fallback.count() != 0 {
		t.Fatalf("disabled: %+v %v", disabled, err)
	}
}

func TestLyricsResolutionLocalOnlyNeverFetches(t *testing.T) {
	s, _, native := newMigrationLyricsFixture(t)
	fallback := &migrationFallback{}
	s.EnableLyricsFallback(fallback)
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{Policy: music.LocalOnly})
	if err != nil || native.count() != 0 || fallback.count() != 0 || r.Updated != nil {
		t.Fatalf("local-only: %+v %v", r, err)
	}
}
