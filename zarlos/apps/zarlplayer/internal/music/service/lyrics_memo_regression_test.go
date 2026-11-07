package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestLyricsMemoNegativeRoundTrip(t *testing.T) {
	ctx := t.Context()
	s, store, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 429, RetryAfter: 2 * time.Minute})
	first, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || record.Outcome != "http" || record.Status != 429 {
		t.Fatalf("durable provider denial: %+v %v", record, err)
	}
	one := first.Value.(music.LyricsDetails)
	if one.State != music.Unavailable || one.Problem == nil || one.Problem.HTTPStatus != 429 || one.Problem.Category != "provider" || !one.RetryAt.Equal(record.RetryAt) || e.count() != 1 {
		t.Fatalf("first provider response: %+v calls=%d", first, e.count())
	}
	second, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	two := second.Value.(music.LyricsDetails)
	if two.State != music.Unavailable || two.Problem == nil || two.Problem.HTTPStatus != 429 || two.Problem.Category != one.Problem.Category || !two.RetryAt.Equal(one.RetryAt) || second.State.Layer != music.Memory || e.count() != 1 {
		t.Fatalf("memo roundtrip: %+v calls=%d", second, e.count())
	}
	var httpErr *music.LyricsHTTPError
	if _, err := s.Lyrics(ctx, migratedLyricsA); !errors.As(err, &httpErr) || httpErr.Status != 429 || e.count() != 1 {
		t.Fatalf("public lyrics adapter: %v calls=%d", err, e.count())
	}
}

func TestLyricsMemoSource503RestartAndInvalidWire(t *testing.T) {
	ctx := t.Context()
	s, store, e := newMigrationLyricsFixture(t)
	old := music.Lyrics{TrackURI: migratedLyricsA, Source: "lrclib", Lines: []music.LyricLine{{Text: "kept"}}}
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Document: old, CheckedAt: time.Now().Add(-time.Hour), Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	d := first.Value.(music.LyricsDetails)
	if d.State != music.Stale || d.Source != "lrclib" || d.Document.Lines[0].Text != "kept" || d.Document.RefreshError != "lyrics HTTP status 503" || d.Problem == nil || d.Problem.HTTPStatus != 503 || e.count() != 0 {
		t.Fatalf("source warning: %+v", first)
	}
	// A new service has no RAM memo; its source and warning must come from SQL.
	s2 := service.New(ctx, store, e, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s2.Close(); err != nil {
			t.Error(err)
		}
	})
	restarted, err := s2.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	d2 := restarted.Value.(music.LyricsDetails)
	if d2.Source != "lrclib" || d2.Document.Lines[0].Text != "kept" || d2.Document.RefreshError != d.Document.RefreshError || d2.Problem == nil || d2.Problem.HTTPStatus != 503 || e.count() != 0 {
		t.Fatalf("restart source warning: %+v", restarted)
	}
	// An invalid wire document must not replace a valid source or synthesize HTTP denial.
	s3, store3, e3 := newMigrationLyricsFixture(t)
	e3.respond(music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{Text: "wrong identity"}}}, nil)
	_, err = s3.Lyrics(ctx, migratedLyricsA)
	if !errors.Is(err, music.ErrLyricsInvalid) {
		t.Fatalf("invalid identity: %v", err)
	}
	record, _, err := store3.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || record.Outcome == "http" || !record.CheckedAt.IsZero() || len(record.Document.Lines) != 0 {
		t.Fatalf("invalid wire persisted: %+v %v", record, err)
	}
}
