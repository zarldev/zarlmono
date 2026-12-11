package service_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestRequestFailureCanceledContextPersistsAndRetainsHTTP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "cooldown.sqlite")
		store, openErr := library.Open(path)
		if openErr != nil {
			t.Fatal(openErr)
		}
		t.Cleanup(func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		})
		e := newSavedMigrationEngine("a")
		denial := &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}
		e.fail["artists"] = denial
		e.fail["albums"] = context.Canceled
		s := newSavedMigrationService(t, store, e, "a")
		ctx, cancel := context.WithCancel(t.Context())
		if _, err := s.SavedCollections(ctx); err != nil {
			t.Fatal(err)
		}
		cancel()
		synctest.Wait()
		status, deadline, found, err := store.RequestState(t.Context(), "a", "spotify-library:saved", "artists")
		if err != nil || !found || status != 429 || time.Until(deadline) < 50*time.Minute {
			t.Fatalf("deadline: %d %v %v %v", status, deadline, found, err)
		}
		_, _, found, err = store.RequestState(t.Context(), "a", "spotify-library:saved", "albums")
		if err != nil || found {
			t.Fatalf("canceled transport cached: %v %v", found, err)
		}
		// A new playback identity cannot write a failure under the previous account.
		e.mu.Lock()
		e.state.Account = "other"
		e.mu.Unlock()
		s.RetrySavedCollections()
		if _, err := s.SavedCollections(t.Context()); !errors.Is(err, service.ErrLibraryNotConnected) {
			t.Fatalf("old account request: %v", err)
		}
		synctest.Wait()
		_, _, found, err = store.RequestState(t.Context(), "a", "spotify-library:saved", "albums")
		if err != nil || found {
			t.Fatalf("old account cached: %v %v", found, err)
		}
		// A canceled transport result does not overwrite the previously observed denial.
		got, err := s.LibraryRequestStatus(t.Context())
		if err != nil || got.HTTPStatus != 0 {
			t.Fatalf("old identity exposed cooldown: %+v %v", got, err)
		}
		e.mu.Lock()
		e.state.Account = "a"
		e.mu.Unlock()
		if err := store.ClearRequestState(t.Context(), "a", "spotify-library", "api"); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		if _, err := db.ExecContext(t.Context(), `CREATE TRIGGER reject_deadline BEFORE INSERT ON request_state BEGIN SELECT RAISE(ABORT, 'deadline write rejected'); END`); err != nil {
			t.Fatal(err)
		}
		e.muSaved.Lock()
		e.fail["albums"] = denial
		e.muSaved.Unlock()
		s.RetrySavedCollections()
		if _, err := s.SavedCollections(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		collections, err := s.SavedCollections(t.Context())
		if err != nil || !strings.Contains(collections.AlbumState, "429") || !strings.Contains(collections.AlbumState, "deadline write rejected") {
			t.Fatalf("provider/storage error join: %+v %v", collections, err)
		}
	})
}

func TestLyricsDeadlinePersistsHTTPWithoutPromotingCanceledFlight(t *testing.T) {
	t.Run("canceled fallback response", func(t *testing.T) {
		f := newServiceFixture(t)
		f.engine.mu.Lock()
		f.engine.state.Track = music.Track{URI: migratedLyricsA, Title: "Track", Artist: "Artist", DurationMS: 120000}
		f.engine.mu.Unlock()
		request, cancel := context.WithCancel(t.Context())
		defer cancel()
		provider := &deadlineCancelFallback{cancel: cancel}
		f.EnableLyricsFallback(provider)
		_, err := f.Lyrics(request, migratedLyricsA)
		if !errors.Is(err, context.Canceled) || provider.calls != 1 {
			t.Fatalf("canceled source: %v calls=%d", err, provider.calls)
		}
		status, deadline, found, err := f.store.RequestState(t.Context(), "@lyrics-provider", "lrclib", "get")
		if err != nil || !found || status != 429 || time.Until(deadline) < 50*time.Minute {
			t.Fatalf("canceled denial: %d %v %v %v", status, deadline, found, err)
		}
		record, found, err := f.store.GetSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib")
		if err != nil || found && record.Outcome == "success" {
			t.Fatalf("canceled publication: %+v %v %v", record, found, err)
		}
	})
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "lyrics.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Track: music.Track{URI: migratedLyricsB, Title: "prior"}}}}
	s := service.New(ctx, store, e, t.TempDir(), "a")
	const a = migratedLyricsA
	const b = migratedLyricsB
	prior := library.LyricsRecord{Document: music.Lyrics{TrackURI: b, Lines: []music.LyricLine{{Text: "kept"}}}, Outcome: "success", CheckedAt: time.Now().Add(-30 * 24 * time.Hour)}
	if err := store.PutLyrics(ctx, "a", b, prior); err != nil {
		t.Fatal(err)
	}
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 503})
	result, err := s.Get(ctx, music.LYRICS, b, music.Query{Policy: music.Revalidate})
	if result.Updated != nil {
		select {
		case <-result.Updated:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err != nil {
		t.Fatalf("stale source: %v", err)
	}
	if record, found, err := store.GetLyrics(ctx, "a", b); err != nil || !found || record.Status != 503 {
		t.Fatalf("stale provider result: %+v %v %v", record, found, err)
	}
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 429, RetryAfter: time.Hour})
	_, err = s.Lyrics(ctx, a)
	var httpErr *music.LyricsHTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 429 || e.count() != 2 {
		t.Fatalf("source: %v calls=%d", err, e.count())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	record, found, err := reopened.GetLyrics(ctx, "a", a)
	if err != nil || !found || record.Status != 429 || record.Outcome != "http" || time.Until(record.RetryAt) < 50*time.Minute || !record.CheckedAt.IsZero() {
		t.Fatalf("durable denial: %+v %v %v", record, found, err)
	}
	stale, found, err := reopened.GetLyrics(ctx, "a", b)
	if err != nil || !found || stale.Status != 503 || len(stale.Document.Lines) != 1 || stale.Document.Lines[0].Text != "kept" || !stale.CheckedAt.Equal(prior.CheckedAt.Truncate(time.Millisecond)) {
		t.Fatalf("lost prior document: %+v %v %v", stale, found, err)
	}
	second := service.New(ctx, reopened, e, t.TempDir(), "a")
	defer second.Close()
	before := e.count()
	_, err = second.Lyrics(ctx, a)
	if !errors.As(err, &httpErr) || httpErr.Status != 429 || e.count() != before {
		t.Fatalf("retry: %v calls=%d", err, e.count())
	}
}
