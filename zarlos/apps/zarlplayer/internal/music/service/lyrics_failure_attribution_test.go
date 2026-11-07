package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestFallback503IsAttributedToAttemptedSourceNotGenericProvider(t *testing.T) {
	ctx := t.Context()
	s, store, native := newMigrationLyricsFixture(t)
	nativeRetry := time.Now().Add(5 * time.Minute)
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: nativeRetry}); err != nil {
		t.Fatal(err)
	}
	fallback := &migrationFallback{failure: &music.LyricsHTTPError{Status: 503}}
	s.EnableLyricsFallback(fallback)
	result, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	component := result.Value.(music.LyricsDetails).LyricsComponent
	if component.State != music.Unavailable || component.Source != "lrclib" || component.Problem == nil || component.Problem.HTTPStatus != 503 || component.Problem.Provenance != "lrclib" {
		t.Fatalf("fallback failure lost its source: %+v", component)
	}
	if native.count() != 0 || fallback.count() != 1 {
		t.Fatalf("fallback was not used independently: native=%d fallback=%d", native.count(), fallback.count())
	}
	logResult, err := s.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	logs := logResult.Value.(music.LogDetails).Entries
	attempted, failed := false, false
	for _, entry := range logs {
		if entry.Operation != "get lyrics" {
			continue
		}
		if entry.Component == "lrclib" && entry.Level == "info" && entry.Message == "requesting fallback lyrics" && entry.Layer == music.Provider {
			attempted = true
		}
		if entry.HTTPStatus == 503 {
			if entry.Component != "lrclib" || entry.Cached || entry.Message != "fallback unavailable; no cached lyrics" {
				t.Fatalf("negative result was reported as generic/cached lyric content: %+v", entry)
			}
			failed = true
		}
	}
	if !attempted || !failed {
		t.Fatalf("diagnostics do not explain attempted fallback: %+v", logs)
	}
	if _, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{}); err != nil {
		t.Fatal(err)
	}
	if native.count() != 0 || fallback.count() != 1 {
		t.Fatal("reading the failure retried a cooling source")
	}
	record, _, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || record.RetryAt.UnixMilli() != nativeRetry.UnixMilli() {
		t.Fatal("fallback changed the native denial deadline")
	}
}

func TestPreciseLyricProblemSourceSurvivesMissingDocumentSource(t *testing.T) {
	ctx := t.Context()
	s, store, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	fallback := &migrationFallback{failure: &music.LyricsHTTPError{Status: 503}}
	s.EnableLyricsFallback(fallback)
	// A TRACK projection has no lyric document source, but the attempted source
	// is still available as the problem provenance.
	if err := store.PutTrackMetadata(ctx, "a", []music.Track{{URI: migratedLyricsA, Title: "Title", Artist: "Artist", DurationMS: 120000}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// LYRICS is the public foreground read; TRACK enrichment may return a
	// Pending component plus Updated while that same work is still running.
	if _, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Parts: music.LyricsPart}); err != nil {
		t.Fatal(err)
	}
	track, err := s.Get(ctx, music.TRACK, migratedLyricsA, music.Query{Parts: music.LyricsPart, Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	if track.Value.(music.TrackDetails).Lyrics.Problem == nil {
		t.Fatalf("missing lyric problem: %+v", track)
	}
	logs, err := s.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	var attributed bool
	for _, entry := range logs.Value.(music.LogDetails).Entries {
		if entry.Operation == "get lyrics" && entry.HTTPStatus == 503 {
			if entry.Component != "lrclib" || entry.Cached {
				t.Fatalf("precise source replaced by missing document source: %+v", entry)
			}
			attributed = true
		}
	}
	if !attributed {
		t.Fatalf("missing attributed diagnostic: %+v", logs.Value)
	}
	// Retain actual cached fallback text while a subsequent fallback refresh fails.
	doc := music.Lyrics{TrackURI: migratedLyricsB, Source: "lrclib", Lines: []music.LyricLine{{Text: "stored words"}}}
	// A real cache must first commit usable content; an HTTP failure may retain
	// an existing document but cannot manufacture a new success snapshot.
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsB, "lrclib", library.LyricsRecord{Outcome: "success", Document: doc, CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsB, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, Document: doc, CheckedAt: time.Now().Add(-25 * time.Hour), RetryAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutLyrics(ctx, "a", migratedLyricsB, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	// Use a fresh public service owner, as the original diagnostic test used a
	// fresh recorder. A preceding uncached 503 with the same absolute retry key
	// must not make this independent cached-content assertion race dedup timing.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = service.New(ctx, store, &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, t.TempDir(), "a")
	s.EnableLyricsFallback(&migrationFallback{})
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	r, err := s.Get(ctx, music.LYRICS, migratedLyricsB, music.Query{Policy: music.LocalOnly})
	if err != nil || r.Value.(music.LyricsDetails).State != music.Stale {
		t.Fatalf("cached fallback: %+v %v", r, err)
	}
	logs, err = s.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	var cached bool
	for _, entry := range logs.Value.(music.LogDetails).Entries {
		if entry.Operation == "get lyrics" && entry.Message == "fallback unavailable; using cached lyrics" {
			if !entry.Cached || entry.Component != "lrclib" {
				t.Fatalf("actual cached lyric content lost its cache/source marker: %+v", entry)
			}
			cached = true
		}
	}
	if !cached {
		t.Fatalf("missing cached fallback diagnostic: %+v", logs.Value)
	}
}
