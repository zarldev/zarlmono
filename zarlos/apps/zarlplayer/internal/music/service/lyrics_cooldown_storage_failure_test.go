package service_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func cooldownStorageFixture(t *testing.T) (*service.Service, *library.Store, *migrationLyricsEngine, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lyrics.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	native := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}}
	s := service.New(t.Context(), store, native, t.TempDir(), "a")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		s.Close()
		store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
		if err := db.Close(); err != nil {
			t.Error(err)
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, store, native, db
}

func TestCooldownReadFailureDoesNotHideNativeLyrics(t *testing.T) {
	s, store, native, db := cooldownStorageFixture(t)
	fallback := &migrationFallback{}
	s.EnableLyricsFallback(fallback)
	doc := music.Lyrics{TrackURI: migratedLyricsA, Source: "spotify", Lines: []music.LyricLine{{Text: "local words"}}}
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsA, library.LyricsRecord{Outcome: "success", Document: doc, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE request_state (broken INTEGER)`); err != nil {
		t.Fatal(err)
	}
	got, err := s.Lyrics(t.Context(), migratedLyricsA)
	if err != nil || len(got.Lines) == 0 || got.Lines[0].Text != "local words" || native.count() != 0 || fallback.count() != 0 {
		t.Fatalf("cached native lyrics hidden: %+v %v", got, err)
	}
	native.respond(music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{Text: "native words"}}}, nil)
	got, err = s.Lyrics(t.Context(), migratedLyricsB)
	if err != nil || len(got.Lines) == 0 || got.Lines[0].Text != "native words" || native.count() != 1 || fallback.count() != 0 {
		t.Fatalf("native request blocked by optional cooldown storage: %+v %v", got, err)
	}
	native.respond(music.Lyrics{}, music.ErrLyricsUnavailable)
	_, err = s.Lyrics(t.Context(), "spotify:track:0123456789012345678903")
	if err == nil || fallback.count() != 0 {
		t.Fatalf("fallback admission must fail closed on unreadable cooldown state: %v calls=%d", err, fallback.count())
	}
}

func TestCooldownWriteFailurePreservesHTTPAndTrackRecord(t *testing.T) {
	s, store, native, db := cooldownStorageFixture(t)
	native.respond(music.Lyrics{}, music.LyricsHTTPError{Status: 403})
	fallback := &migrationFallback{failure: music.LyricsHTTPError{Status: 503, RetryAfter: 3 * time.Minute}}
	s.EnableLyricsFallback(fallback)
	if err := store.PutTrackMetadata(t.Context(), "a", []music.Track{{URI: migratedLyricsA, Title: "Track", Artist: "Artist", DurationMS: 1000}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.RequestState(t.Context(), "@lyrics-provider", "lrclib", "get"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER deny_cooldown BEFORE INSERT ON request_state BEGIN SELECT RAISE(ABORT,'fixture cooldown write failure'); END`); err != nil {
		t.Fatal(err)
	}
	_, err := s.Lyrics(t.Context(), migratedLyricsA)
	var httpErr *music.LyricsHTTPError
	var valueErr music.LyricsHTTPError
	if (!errors.As(err, &httpErr) || httpErr.Status != 503) && (!errors.As(err, &valueErr) || valueErr.Status != 503) || fallback.count() != 1 {
		t.Fatalf("lost provider response: %v calls=%d", err, fallback.count())
	}
	record, found, err := store.GetSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib")
	if err != nil || !found || record.Status != 503 || record.RetryAt.Before(time.Now().Add(2*time.Minute)) {
		t.Fatalf("lost independent track deadline: %+v found=%v err=%v", record, found, err)
	}
}
