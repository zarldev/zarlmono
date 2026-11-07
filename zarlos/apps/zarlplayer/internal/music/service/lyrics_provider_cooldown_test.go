package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

const cooldownAccount, cooldownService, cooldownItem = "@lyrics-provider", "lrclib", "get"
const cooldownStaleURI = "spotify:track:0123456789012345678903"

func seedCooldown(t *testing.T, s *service.Service, native *migrationLyricsEngine, status int, retry time.Duration) {
	t.Helper()
	native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	s.EnableLyricsFallback(&migrationFallback{failure: &music.LyricsHTTPError{Status: status, RetryAfter: retry}})
	if _, err := s.Lyrics(t.Context(), migratedLyricsA); err == nil {
		t.Fatal("expected denial")
	}
}
func checkGate(t *testing.T, store *library.Store, status int, retry time.Time) {
	t.Helper()
	got, at, found, err := store.RequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem)
	if err != nil || !found || got != status || at.UnixMilli() != retry.UnixMilli() {
		t.Fatalf("gate status=%d at=%v found=%v err=%v", got, at, found, err)
	}
}

func TestLRCLIBCooldownScopeAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lyrics.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	native := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Track: music.Track{URI: migratedLyricsA, Title: "Title", Artist: "Artist", DurationMS: 120000}}}}
	s := service.New(t.Context(), store, native, t.TempDir(), "a")
	seedCooldown(t, s, native, 429, 20*time.Minute)
	status, deadline, found, err := store.RequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem)
	if err != nil || !found || status != 429 {
		t.Fatalf("gate: %d %v %v", status, found, err)
	}
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsB, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	s.EnableLyricsFallback(&migrationFallback{})
	for _, uri := range []string{migratedLyricsA, migratedLyricsB} {
		r, err := s.Get(t.Context(), music.LYRICS, uri, music.Query{Policy: music.LocalOnly})
		if err != nil {
			t.Fatal(err)
		}
		d := r.Value.(music.LyricsDetails)
		// The first track also has its own denial, whose timestamp may precede the gate.
		if uri == migratedLyricsA {
			if d.Problem == nil || d.Problem.HTTPStatus != 429 {
				t.Fatalf("track %s: %+v", uri, d)
			}
			continue
		}
		if d.Problem == nil || d.Problem.HTTPStatus != 429 || !d.Problem.RetryAt.Equal(deadline) {
			t.Fatalf("track %s: %+v", uri, d)
		}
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
	defer store.Close()
	other := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "b"}}}
	s = service.New(t.Context(), store, other, t.TempDir(), "b")
	defer s.Close()
	s.EnableLyricsFallback(&migrationFallback{})
	if err := store.PutLyrics(t.Context(), "b", migratedLyricsB, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	d := r.Value.(music.LyricsDetails)
	if d.Problem == nil || d.Problem.HTTPStatus != 429 || !d.Problem.RetryAt.Equal(deadline) {
		t.Fatalf("reopened: %+v", d)
	}
	for _, key := range [][3]string{{"a", cooldownService, cooldownItem}, {cooldownAccount, "spotify-library", "api"}} {
		_, _, found, err := store.RequestState(t.Context(), key[0], key[1], key[2])
		if err != nil || found {
			t.Fatalf("scope leaked: %+v found=%v err=%v", key, found, err)
		}
	}
}

func TestLRCLIBCooldownDeadlineAndReadOnly(t *testing.T) {
	s, store, native := newMigrationLyricsFixture(t)
	seedCooldown(t, s, native, 429, 30*time.Minute)
	status, first, _, err := store.RequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []struct {
		status   int
		deadline time.Time
	}{{503, first.Add(-time.Minute)}, {429, first.Add(-time.Minute)}} {
		if err := store.PutRequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem, input.status, input.deadline); err != nil {
			t.Fatal(err)
		}
		checkGate(t, store, status, first)
	}
	// A provider configuration change and successful local read cannot reset a shared denial.
	s.EnableLyricsFallback(&migrationFallback{value: music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{Text: "success"}}}})
	checkGate(t, store, 429, first)
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsB, library.LyricsRecord{Outcome: "success", Document: music.Lyrics{TrackURI: migratedLyricsB, Source: "spotify", Lines: []music.LyricLine{{Text: "success"}}}, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	if d := r.Value.(music.LyricsDetails); d.State != music.Ready || d.Document.Lines[0].Text != "success" {
		t.Fatalf("successful local read: %+v", d)
	}
	checkGate(t, store, 429, first)
	for range 3 {
		_, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.LocalOnly})
		if err != nil {
			t.Fatal(err)
		}
		checkGate(t, store, 429, first)
	}
	later := first.Add(time.Hour)
	if err := store.PutRequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem, 503, later); err != nil {
		t.Fatal(err)
	}
	checkGate(t, store, 429, later)
	if err := store.PutRequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem, 503, later.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	checkGate(t, store, 429, later.Add(time.Hour))
}

func TestEffectiveLRCLIBRecordPrecedenceAndStaleDocument(t *testing.T) {
	s, store, native := newMigrationLyricsFixture(t)
	seedCooldown(t, s, native, 503, 20*time.Minute)
	_, gate, _, err := store.RequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem)
	if err != nil {
		t.Fatal(err)
	}
	doc := music.Lyrics{TrackURI: migratedLyricsB, Source: "lrclib", Lines: []music.LyricLine{{Text: "old"}}}
	fresh := library.LyricsRecord{Document: doc, CheckedAt: time.Now().Add(-time.Hour), Outcome: "success"}
	if err := store.PutSourceLyrics(t.Context(), "a", migratedLyricsB, "lrclib", fresh); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	if d := r.Value.(music.LyricsDetails); d.Document.Lines[0].Text != "old" || d.State != music.Ready {
		t.Fatalf("fresh: %+v", d)
	}
	longer := library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: gate.Add(time.Hour)}
	if err := store.PutSourceLyrics(t.Context(), "a", migratedLyricsB, "lrclib", longer); err != nil {
		t.Fatal(err)
	}
	s.EnableLyricsFallback(&migrationFallback{})
	r, err = s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	if d := r.Value.(music.LyricsDetails); d.Problem == nil || d.Problem.HTTPStatus != 429 || d.Problem.RetryAt.UnixMilli() != longer.RetryAt.UnixMilli() {
		t.Fatalf("longer negative: %+v", d)
	}
	stale := library.LyricsRecord{Document: music.Lyrics{TrackURI: cooldownStaleURI, Source: "lrclib", Lines: []music.LyricLine{{Text: "old"}}}, CheckedAt: time.Now().Add(-25 * time.Hour), Outcome: "transient", FailureKind: "timeout"}
	if err := store.PutLyrics(t.Context(), "a", cooldownStaleURI, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSourceLyrics(t.Context(), "a", cooldownStaleURI, "lrclib", library.LyricsRecord{Document: stale.Document, CheckedAt: stale.CheckedAt, Outcome: "success"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSourceLyrics(t.Context(), "a", cooldownStaleURI, "lrclib", stale); err != nil {
		t.Fatal(err)
	}
	s.EnableLyricsFallback(&migrationFallback{})
	r, err = s.Get(t.Context(), music.LYRICS, cooldownStaleURI, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	d := r.Value.(music.LyricsDetails)
	if d.State != music.Stale || d.Document.Lines[0].Text != "old" || d.Document.RefreshError == "" || d.Problem == nil || d.Problem.HTTPStatus != 503 || !d.Problem.RetryAt.Equal(gate) {
		t.Fatalf("stale overlay: %+v", d)
	}
	stored, _, err := store.GetSourceLyrics(t.Context(), "a", cooldownStaleURI, "lrclib")
	if err != nil || stored.Outcome != "transient" || stored.FailureKind != "timeout" || stored.Status != 0 {
		t.Fatalf("overlay persisted: %+v %v", stored, err)
	}
	if err := store.ClearRequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem, 503, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	s.EnableLyricsFallback(&migrationFallback{})
	r, err = s.Get(t.Context(), music.LYRICS, cooldownStaleURI, music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	if d := r.Value.(music.LyricsDetails); d.Problem != nil && d.Problem.HTTPStatus == 503 {
		t.Fatalf("expired gate active: %+v", d)
	}
}

func TestLyricsFallbackAdmissionWaitCancellationAndRelease(t *testing.T) {
	s, store, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	held := &heldSharedFallback{entered: make(chan struct{}), release: make(chan struct{})}
	s.EnableLyricsFallback(held)
	if err := store.PutTrackMetadata(t.Context(), "a", []music.Track{{URI: migratedLyricsB, Title: "B", Artist: "Artist", DurationMS: 1000}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	firstCtx := t.Context()
	go func() { _, err := s.Lyrics(firstCtx, migratedLyricsA); first <- err }()
	select {
	case <-held.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("fallback not entered")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Lyrics(ctx, migratedLyricsB); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if _, err := s.Lyrics(ctx, migratedLyricsB); !errors.Is(err, context.DeadlineExceeded) {
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting: %v", err)
		}
	}
	close(held.release)
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not join")
	}
}

func TestLyricsFallbackAdmissionServiceCancellationWhileWaiting(t *testing.T) {
	s, store, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	held := &heldSharedFallback{entered: make(chan struct{}), release: make(chan struct{})}
	s.EnableLyricsFallback(held)
	if err := store.PutTrackMetadata(t.Context(), "a", []music.Track{{URI: migratedLyricsB, Title: "B", Artist: "Artist", DurationMS: 1000}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	first, second := make(chan error, 1), make(chan error, 1)
	ctx := t.Context()
	go func() { _, err := s.Lyrics(ctx, migratedLyricsA); first <- err }()
	select {
	case <-held.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("fallback not entered")
	}
	go func() { _, err := s.Lyrics(ctx, migratedLyricsB); second <- err }()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan error{first, second} {
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("service cancellation: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("waiter did not join")
		}
	}
}
