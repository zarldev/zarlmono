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

func TestLyricsPersistenceAcrossServices(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "cache.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	engine := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, value: music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{StartMS: 5, Text: "first"}}}}
	s := service.New(ctx, store, engine, t.TempDir(), "a")
	first, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || first.Cached {
		t.Fatalf("native: %+v %v", first, err)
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
	engine2 := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, failure: errors.New("must not fetch")}
	s2 := service.New(ctx, store, engine2, t.TempDir(), "a")
	t.Cleanup(func() {
		if err := s2.Close(); err != nil {
			t.Error(err)
		}
	})
	got, err := s2.Lyrics(ctx, migratedLyricsA)
	if err != nil || len(got.Lines) == 0 || got.Lines[0].Text != "first" || !got.Cached || engine2.count() != 0 {
		t.Fatalf("durable: %+v %v calls=%d", got, err, engine2.count())
	}
	record, found, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || !found || record.CheckedAt.IsZero() || record.CheckedAt.Add(24*time.Hour).Before(time.Now()) {
		t.Fatalf("durable deadline: %+v %v", record, err)
	}
	changed := music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{Text: "changed on disk"}}}
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Document: changed, Outcome: "success", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	result, err := s2.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: music.Revalidate})
	if err != nil {
		t.Fatal(err)
	}
	again := result.Value.(music.LyricsDetails).Document
	if len(again.Lines) == 0 || again.Lines[0].Text != "changed on disk" || !again.Cached || engine2.count() != 0 {
		t.Fatalf("second read must use durable source: %+v calls=%d", again, engine2.count())
	}
}

func TestLyricsPersistedCooldownPromotesOnlyRemainingLifetime(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	ctx := t.Context()
	retry := time.Now().Add(2 * time.Minute).Truncate(time.Millisecond)
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "unavailable", RetryAt: retry}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lyrics(ctx, migratedLyricsA); !errors.Is(err, music.ErrLyricsUnavailable) {
		t.Fatalf("persisted negative: %v", err)
	}
	record, _, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || !record.RetryAt.Equal(retry) || e.count() != 0 {
		t.Fatalf("negative durable deadline: %+v %v calls=%d", record, err, e.count())
	}
	if err := store.PutLyrics(ctx, "a", migratedLyricsB, library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lyrics(ctx, migratedLyricsB); err == nil || e.count() != 0 {
		t.Fatalf("updated durable cooldown: %v calls=%d", err, e.count())
	}
	checked := time.Now().Add(-24*time.Hour + 2*time.Minute).Truncate(time.Millisecond)
	old := music.Lyrics{TrackURI: "spotify:track:0123456789012345678903", Lines: []music.LyricLine{{Text: "old"}}}
	if err := store.PutLyrics(ctx, "a", old.TrackURI, library.LyricsRecord{Document: old, Outcome: "success", CheckedAt: checked}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutLyrics(ctx, "a", old.TrackURI, library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(5 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Lyrics(ctx, old.TrackURI)
	if err != nil || got.RefreshError == "" || len(got.Lines) == 0 || got.Lines[0].Text != "old" {
		t.Fatalf("persisted stale warning: %+v %v", got, err)
	}
	record, _, err = store.GetLyrics(ctx, "a", old.TrackURI)
	if err != nil || !record.CheckedAt.Equal(checked) || record.RetryAt.Before(time.Now().Add(time.Minute)) {
		t.Fatalf("stale durable deadlines: %+v %v", record, err)
	}
}

func TestLyricsPersistenceNegativeAndStaleRefresh(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	ctx := t.Context()
	for i, tc := range []struct {
		outcome string
		status  int
		want    error
	}{{"unavailable", 0, music.ErrLyricsUnavailable}, {"http", 403, nil}, {"http", 429, nil}} {
		uri := []string{migratedLyricsA, migratedLyricsB, "spotify:track:0123456789012345678903"}[i]
		if err := store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Outcome: tc.outcome, Status: tc.status, RetryAt: time.Now().Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		got, err := s.Lyrics(ctx, uri)
		if len(got.Lines) != 0 {
			t.Fatalf("negative: %+v", got)
		}
		if tc.want != nil && !errors.Is(err, tc.want) {
			t.Fatalf("negative: %v", err)
		}
		if tc.status != 0 {
			var h *music.LyricsHTTPError
			if !errors.As(err, &h) || h.Status != tc.status {
				t.Fatalf("status: %v", err)
			}
		}
	}
	if e.count() != 0 {
		t.Fatalf("negative requested provider %d times", e.count())
	}
	uri := "spotify:track:0123456789012345678904"
	old := music.Lyrics{TrackURI: uri, Provider: "native", Lines: []music.LyricLine{{StartMS: 13, Text: "old"}}}
	if err := store.PutLyrics(ctx, "a", uri, library.LyricsRecord{Document: old, Outcome: "success", CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 503})
	e.mu.Lock()
	e.entered = make(chan struct{}, 1)
	e.release = make(chan struct{})
	e.mu.Unlock()
	result, err := s.Get(ctx, music.LYRICS, uri, music.Query{Policy: music.Revalidate})
	if err != nil {
		t.Fatal(err)
	}
	got := result.Value.(music.LyricsDetails).Document
	if len(got.Lines) == 0 || got.Lines[0].Text != "old" || !got.Cached {
		t.Fatalf("stale: %+v %v", got, err)
	}
	select {
	case <-e.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not start")
	}
	close(e.release)
	select {
	case <-result.Updated:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not finish")
	}
	got, err = s.Lyrics(ctx, uri)
	if err != nil || got.RefreshError != "lyrics HTTP status 503" || got.Lines[0].Text != "old" {
		t.Fatalf("fallback: %+v %v", got, err)
	}
}

func TestLyricsStaleSuccessAndWrongProviderIdentity(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	ctx := t.Context()
	old := music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{StartMS: 1, Text: "old"}}}
	checked := time.Now().Add(-25 * time.Hour)
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Document: old, Outcome: "success", CheckedAt: checked}); err != nil {
		t.Fatal(err)
	}
	e.respond(music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{Text: "other account/track"}}}, nil)
	result, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: music.Revalidate})
	if err != nil {
		t.Fatal(err)
	}
	got := result.Value.(music.LyricsDetails).Document
	if len(got.Lines) == 0 || got.Lines[0].Text != "old" {
		t.Fatalf("stale: %+v %v", got, err)
	}
	if result.Updated == nil {
		t.Fatal("no refresh")
	}
	select {
	case <-result.Updated:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not finish")
	}
	r, found, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || !found || r.Outcome != "success" || len(r.Document.Lines) == 0 || r.Document.Lines[0].Text != "old" || !r.CheckedAt.Equal(checked.Truncate(time.Millisecond)) {
		t.Fatalf("wrong provider overwrote document: %+v %v", r, err)
	}
	oldB := music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{Text: "old"}}}
	if err := store.PutLyrics(ctx, "a", migratedLyricsB, library.LyricsRecord{Outcome: "success", Document: oldB, CheckedAt: checked}); err != nil {
		t.Fatal(err)
	}
	e.respond(music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{StartMS: 99, Text: "new"}}}, nil)
	result, err = s.Get(ctx, music.LYRICS, migratedLyricsB, music.Query{Policy: music.Revalidate})
	if err != nil {
		t.Fatal(err)
	}
	got = result.Value.(music.LyricsDetails).Document
	if len(got.Lines) == 0 || got.Lines[0].Text != "old" {
		t.Fatalf("stale pending: %+v %v", got, err)
	}
	if result.Updated == nil {
		t.Fatal("no pending refresh")
	}
	select {
	case <-result.Updated:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh not committed")
	}
	r, found, err = store.GetLyrics(ctx, "a", migratedLyricsB)
	if err != nil || !found || r.Outcome != "success" || len(r.Document.Lines) == 0 || r.Document.Lines[0].Text != "new" || !r.CheckedAt.After(checked) || r.Document.Lines[0].StartMS != 99 {
		t.Fatalf("stamp/timing: %+v %v", r, err)
	}
	// An expired transient record retaining stale text is also eligible for a new publication.
	transientURI := "spotify:track:0123456789012345678905"
	transientOld := music.Lyrics{TrackURI: transientURI, Lines: []music.LyricLine{{Text: "old"}}}
	if err := store.PutLyrics(ctx, "a", transientURI, library.LyricsRecord{Document: transientOld, Outcome: "success", CheckedAt: checked}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutLyrics(ctx, "a", transientURI, library.LyricsRecord{Outcome: "transient", RetryAt: time.Now().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	e.respond(music.Lyrics{TrackURI: transientURI, Lines: []music.LyricLine{{StartMS: 99, Text: "new"}}}, nil)
	transient, err := s.Get(ctx, music.LYRICS, transientURI, music.Query{Policy: music.Revalidate})
	if err != nil {
		t.Fatal(err)
	}
	if transient.Updated != nil {
		select {
		case <-transient.Updated:
		case <-time.After(3 * time.Second):
			t.Fatal("transient refresh not committed")
		}
	}
	r, found, err = store.GetLyrics(ctx, "a", transientURI)
	if err != nil || !found || r.Outcome != "success" || len(r.Document.Lines) == 0 || r.Document.Lines[0].Text != "new" || !r.CheckedAt.After(checked) || r.Document.Lines[0].StartMS != 99 {
		t.Fatalf("expired transient stamp/timing: %+v %v", r, err)
	}
}
