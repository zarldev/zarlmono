package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type resolutionFallback struct {
	mu           sync.Mutex
	calls        int
	value        music.Lyrics
	err          error
	entered      chan struct{}
	stopped      chan struct{}
	release      chan struct{}
	ignoreCancel bool
}

func (f *resolutionFallback) Lyrics(ctx context.Context, _ music.Track) (music.Lyrics, error) {
	f.mu.Lock()
	f.calls++
	value, err := f.value, f.err
	f.mu.Unlock()
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.stopped != nil {
		defer func() {
			select {
			case f.stopped <- struct{}{}:
			default:
			}
		}()
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			if !f.ignoreCancel {
				return music.Lyrics{}, ctx.Err()
			}
		}
	}
	return value, err
}
func (f *resolutionFallback) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }
func (f *resolutionFallback) set(value music.Lyrics, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.value, f.err = value, err
}
func resolutionTrack(uri string) music.Track {
	return music.Track{URI: uri, Title: "Title", Artist: "Artist", DurationMS: 1000}
}
func resolutionEngineTrack(e *migrationLyricsEngine, track music.Track) {
	e.fixtureEngine.mu.Lock()
	e.fixtureEngine.state.Track = track
	e.fixtureEngine.mu.Unlock()
}
func resolutionWait(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ready() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !ready() {
		t.Fatal("operation did not complete before deadline")
	}
}
func resolutionSignal(t *testing.T, ch <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal(message)
	}
}

func TestLyricsFallbackConsentAndDurability(t *testing.T) {
	ctx := t.Context()
	s, _, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	f := &resolutionFallback{value: music.Lyrics{TrackURI: migratedLyricsA, Provider: "LRCLIB", Lines: []music.LyricLine{{Text: "the words"}}}}
	s.EnableLyricsFallback(f)
	if f.count() != 0 {
		t.Fatal("configuration requested lyrics")
	}
	allowed, err := s.LyricsFallbackConsent(ctx)
	if err != nil || !allowed {
		t.Fatalf("default preference: allowed=%v err=%v", allowed, err)
	}
	doc, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || doc.Source != "lrclib" || f.count() != 1 {
		t.Fatalf("default fallback: %+v %v calls=%d", doc, err, f.count())
	}
	if err := s.SetLyricsFallbackConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	allowed, err = s.LyricsFallbackConsent(ctx)
	if err != nil || allowed {
		t.Fatalf("disabled preference: allowed=%v err=%v", allowed, err)
	}
	if _, err := s.Lyrics(ctx, migratedLyricsA); err == nil || errors.Is(err, service.ErrLyricsFallbackConsentRequired) || f.count() != 1 {
		t.Fatalf("disabled: %v calls=%d", err, f.count())
	}
	if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	doc, err = s.Lyrics(ctx, migratedLyricsA)
	if err != nil || !doc.Cached || f.count() != 1 {
		t.Fatalf("reenabled cache: %+v %v calls=%d", doc, err, f.count())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
func TestLyricsFallbackRequiresMetadataAndValidProviderDocument(t *testing.T) {
	ctx := t.Context()
	s, _, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, music.ErrLyricsUnavailable)
	resolutionEngineTrack(e, music.Track{})
	f := &resolutionFallback{value: music.Lyrics{TrackURI: migratedLyricsB, Instrumental: true}}
	s.EnableLyricsFallback(f)
	if _, err := s.Lyrics(ctx, migratedLyricsA); err == nil || f.count() != 0 {
		t.Fatalf("metadata missing: %v %d", err, f.count())
	}
	resolutionEngineTrack(e, resolutionTrack(migratedLyricsA))
	if _, err := s.Lyrics(ctx, migratedLyricsA); !errors.Is(err, music.ErrLyricsInvalid) {
		t.Fatalf("wrong track: %v", err)
	}
	f.set(music.Lyrics{TrackURI: migratedLyricsA, Instrumental: true}, nil)
	doc, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || !doc.Instrumental || doc.Source != "lrclib" {
		t.Fatalf("instrumental: %+v %v", doc, err)
	}
	doc, err = s.Lyrics(ctx, migratedLyricsA)
	if err != nil || !doc.Cached || !doc.Instrumental {
		t.Fatalf("instrumental cache: %+v %v", doc, err)
	}
}
func TestLyricsFallbackProviderBackoff(t *testing.T) {
	ctx := t.Context()
	s, _, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	f := &resolutionFallback{err: &music.LyricsHTTPError{Status: 429, RetryAfter: time.Hour}}
	s.EnableLyricsFallback(f)
	if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		_, err := s.Lyrics(ctx, migratedLyricsA)
		var h *music.LyricsHTTPError
		if !errors.As(err, &h) || h.Status != 429 {
			t.Fatalf("provider error: %v", err)
		}
	}
	if f.count() != 1 {
		t.Fatalf("backoff calls=%d", f.count())
	}
}
func TestLyricsFallbackCloseCancelsProvider(t *testing.T) {
	ctx := t.Context()
	s, _, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, music.ErrLyricsUnavailable)
	f := &resolutionFallback{entered: make(chan struct{}, 1), stopped: make(chan struct{}, 1), release: make(chan struct{})}
	s.EnableLyricsFallback(f)
	if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	const waiters = 4
	done := make(chan error, waiters)
	for range waiters {
		go func() { _, err := s.Lyrics(ctx, migratedLyricsA); done <- err }()
	}
	resolutionSignal(t, f.entered, "provider not entered")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	resolutionSignal(t, f.stopped, "provider not canceled")
	for i := range waiters {
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("request %d: %v", i, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("request not joined")
		}
	}
}
func TestLyricsFallbackStaleDocumentOn503(t *testing.T) {
	ctx := t.Context()
	s, store, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	f := &resolutionFallback{err: &music.LyricsHTTPError{Status: 503}}
	s.EnableLyricsFallback(f)
	if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	prior := library.LyricsRecord{Document: music.Lyrics{TrackURI: migratedLyricsA, Source: "lrclib", Provider: "LRCLIB", Lines: []music.LyricLine{{Text: "old text"}}}, Outcome: "success", CheckedAt: time.Now().Add(-25 * time.Hour)}
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", prior); err != nil {
		t.Fatal(err)
	}
	got, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || got.Lines[0].Text != "old text" || got.RefreshError == "" {
		t.Fatalf("stale: %+v %v calls=%d", got, err, f.count())
	}
	resolutionWait(t, func() bool { return f.count() != 0 })
	if f.count() != 1 {
		t.Fatalf("refresh not started: %d", f.count())
	}
	// Join the refresh by observing its persisted provider failure.
	resolutionWait(t, func() bool {
		record, found, err := store.GetSourceLyrics(ctx, "a", migratedLyricsA, "lrclib")
		return err == nil && found && record.Outcome == "http" && record.Status == 503
	})
	got, err = s.Lyrics(ctx, migratedLyricsA)
	if err != nil || got.RefreshError == "" || f.count() != 1 {
		t.Fatalf("backoff stale: %+v %v", got, err)
	}
}
func TestLyricsFallbackExplicitAccountRejectsSwitch(t *testing.T) {
	ctx := t.Context()
	s, store, e := newMigrationLyricsFixture(t)
	e.fixtureEngine.mu.Lock()
	e.fixtureEngine.state.Account = "b"
	e.fixtureEngine.mu.Unlock()
	if err := s.SetLyricsFallbackConsentForAccount(ctx, "a", true); !errors.Is(err, service.ErrLibraryNotConnected) {
		t.Fatalf("stale account: %v", err)
	}
	for _, account := range []string{"a", "b"} {
		_, found, err := store.LyricsFallbackSetting(ctx, account)
		if err != nil || found {
			t.Fatalf("unexpected setting for %s: found=%v err=%v", account, found, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = service.New(ctx, store, e, t.TempDir(), "b")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := s.SetLyricsFallbackConsentForAccount(ctx, "b", true); err != nil {
		t.Fatal(err)
	}
	allowed, found, err := store.LyricsFallbackSetting(ctx, "b")
	if err != nil || !found || !allowed {
		t.Fatalf("expected single grant: %v %v %v", allowed, found, err)
	}
}
func TestLyricsFallbackRevokeCancelsFlight(t *testing.T) {
	ctx := t.Context()
	s, store, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, music.ErrLyricsUnavailable)
	f := &resolutionFallback{entered: make(chan struct{}, 1), stopped: make(chan struct{}, 1), release: make(chan struct{}), ignoreCancel: true, value: music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{Text: "words"}}}}
	s.EnableLyricsFallback(f)
	if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := s.Lyrics(ctx, migratedLyricsA); done <- err }()
	resolutionSignal(t, f.entered, "provider not entered")
	if err := s.SetLyricsFallbackConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	resolutionSignal(t, f.stopped, "revocation did not cancel provider")
	select {
	case err := <-done:
		if err == nil || errors.Is(err, service.ErrLyricsFallbackConsentRequired) {
			t.Fatalf("revoked request: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request not joined")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	_, found, err := store.GetSourceLyrics(ctx, "a", migratedLyricsA, "lrclib")
	if err != nil || found {
		t.Fatalf("revoked flight persisted source: found=%v err=%v", found, err)
	}
}
func TestFallbackCanceledWaiterDoesNotCancelSharedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s, _, e := newMigrationLyricsFixture(t)
		var callers sync.WaitGroup
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Error(err)
			}
			callers.Wait()
		})
		e.respond(music.Lyrics{}, music.ErrLyricsUnavailable)
		f := &resolutionFallback{entered: make(chan struct{}, 1), release: make(chan struct{}), value: music.Lyrics{TrackURI: migratedLyricsA, Instrumental: true}}
		s.EnableLyricsFallback(f)
		if err := s.SetLyricsFallbackConsent(ctx, true); err != nil {
			t.Fatal(err)
		}
		firstCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		first := make(chan error, 1)
		callers.Go(func() { _, err := s.Lyrics(firstCtx, migratedLyricsA); first <- err })
		resolutionSignal(t, f.entered, "provider did not start")
		second := make(chan error, 1)
		callers.Go(func() {
			v, err := s.Lyrics(ctx, migratedLyricsA)
			if err == nil && !v.Instrumental {
				err = errors.New("missing instrumental result")
			}
			second <- err
		})
		// Quiescence proves the second caller joined before its predecessor leaves.
		synctest.Wait()
		cancel()
		select {
		case err := <-first:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("first: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("first did not cancel")
		}
		close(f.release)
		select {
		case err := <-second:
			if err != nil {
				t.Fatalf("second: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("second did not complete")
		}
	})
}
