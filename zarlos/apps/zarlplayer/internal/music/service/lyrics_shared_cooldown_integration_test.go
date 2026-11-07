package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func sharedLyricsFixture(t *testing.T) (*service.Service, *library.Store, *migrationLyricsEngine, *migrationFallback) {
	t.Helper()
	s, store, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	f := &migrationFallback{failure: &music.LyricsHTTPError{Status: 429, RetryAfter: 5 * time.Minute}}
	s.EnableLyricsFallback(f)
	if err := store.PutTrackMetadata(t.Context(), "a", []music.Track{{URI: migratedLyricsA, Title: "A", Artist: "Artist", DurationMS: 1000}, {URI: migratedLyricsB, Title: "B", Artist: "Artist", DurationMS: 1000}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return s, store, native, f
}
func sharedGate(t *testing.T, store *library.Store, status int, since time.Time) time.Time {
	t.Helper()
	got, retry, found, err := store.RequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem)
	if err != nil || !found || got != status || retry.Before(since.Add(5*time.Minute-time.Second)) || retry.After(time.Now().Add(5*time.Minute+time.Second)) {
		t.Fatalf("shared gate status=%d retry=%v found=%v err=%v", got, retry, found, err)
	}
	return retry
}
func TestSharedLyricsCooldownActualHTTPAndRecovery(t *testing.T) {
	for _, status := range []int{429, 503} {
		t.Run(string(rune('0'+status/100))+"xx", func(t *testing.T) {
			s, store, _, f := sharedLyricsFixture(t)
			f.failure = &music.LyricsHTTPError{Status: status, RetryAfter: 5 * time.Minute}
			since := time.Now()
			_, err := s.Lyrics(t.Context(), migratedLyricsA)
			var h *music.LyricsHTTPError
			if !errors.As(err, &h) || h.Status != status || f.count() != 1 {
				t.Fatalf("actual denial: %v calls=%d", err, f.count())
			}
			retry := sharedGate(t, store, status, since)
			if err := store.PutLyrics(t.Context(), "a", migratedLyricsB, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			for _, policy := range []music.Query{{Policy: music.LocalOnly}, {Policy: music.Revalidate}, {Policy: music.Revalidate}} {
				r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, policy)
				if err != nil {
					t.Fatal(err)
				}
				d := r.Value.(music.LyricsDetails)
				if d.State != music.Unavailable || d.Source != "lrclib" || d.Problem == nil || d.Problem.HTTPStatus != status || !d.Problem.RetryAt.Equal(retry) || f.count() != 1 {
					t.Fatalf("B gate: %+v calls=%d", d, f.count())
				}
			}
			if _, found, err := store.GetSourceLyrics(t.Context(), "a", migratedLyricsB, "lrclib"); err != nil || found {
				t.Fatalf("synthetic B became durable: found=%v err=%v", found, err)
			}
			if err := s.SetLyricsFallbackConsent(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			if err := s.SetLyricsFallbackConsent(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			s.EnableLyricsFallback(f)
			if _, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.Revalidate}); err != nil {
				t.Fatal(err)
			}
			if f.count() != 1 {
				t.Fatalf("toggle bypassed gate: %d", f.count())
			}
			sharedGate(t, store, status, since)
			if err := store.ClearRequestState(t.Context(), cooldownAccount, cooldownService, cooldownItem); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			f.failure = nil
			f.value = music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{Text: "recovered"}}}
			f.mu.Unlock()
			r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.Revalidate})
			if err != nil || r.Value.(music.LyricsDetails).Document.Lines[0].Text != "recovered" || f.count() != 2 {
				t.Fatalf("recovery: %+v err=%v calls=%d", r, err, f.count())
			}
		})
	}
}
func TestSharedLyricsCooldownReopenAndPositiveProjection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	native := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Track: music.Track{URI: migratedLyricsA, Title: "A", Artist: "Artist", DurationMS: 1000}}}, failure: &music.LyricsHTTPError{Status: 403}}
	s := service.New(t.Context(), store, native, t.TempDir(), "a")
	f := &migrationFallback{failure: &music.LyricsHTTPError{Status: 503, RetryAfter: 5 * time.Minute}}
	s.EnableLyricsFallback(f)
	if err := store.PutTrackMetadata(t.Context(), "a", []music.Track{{URI: migratedLyricsA, Title: "A", Artist: "Artist", DurationMS: 1000}, {URI: migratedLyricsB, Title: "B", Artist: "Artist", DurationMS: 1000}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lyrics(t.Context(), migratedLyricsA); err == nil || f.count() != 1 {
		t.Fatalf("initial: %v calls=%d", err, f.count())
	}
	retry := sharedGate(t, store, 503, time.Now().Add(-time.Second))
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
	native = &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a"}}, failure: &music.LyricsHTTPError{Status: 403}}
	s = service.New(t.Context(), store, native, t.TempDir(), "a")
	defer s.Close()
	f = &migrationFallback{}
	s.EnableLyricsFallback(f)
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsB, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.Revalidate})
	if err != nil || r.Value.(music.LyricsDetails).Problem.HTTPStatus != 503 || f.count() != 0 {
		t.Fatalf("reopened: %+v %v calls=%d", r, err, f.count())
	}
	sharedGate(t, store, 503, time.Now().Add(-time.Second))
	fresh := music.Lyrics{TrackURI: migratedLyricsB, Source: "lrclib", Lines: []music.LyricLine{{Text: "fresh local"}}}
	if err := store.PutSourceLyrics(t.Context(), "a", migratedLyricsB, "lrclib", library.LyricsRecord{Document: fresh, Outcome: "success", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r, err = s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.Revalidate})
	if err != nil || r.Value.(music.LyricsDetails).Document.Lines[0].Text != "fresh local" || f.count() != 0 {
		t.Fatalf("fresh: %+v %v calls=%d", r, err, f.count())
	}
	staleDoc := music.Lyrics{TrackURI: migratedLyricsA, Source: "lrclib", Lines: []music.LyricLine{{Text: "stale local"}}}
	if err := store.PutSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib", library.LyricsRecord{Document: staleDoc, Outcome: "success", CheckedAt: time.Now().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "transient", FailureKind: "timeout"}); err != nil {
		t.Fatal(err)
	}
	r, err = s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{Policy: music.Revalidate})
	d := r.Value.(music.LyricsDetails)
	if err != nil || d.State != music.Stale || d.Source != "lrclib" || d.Document.Lines[0].Text != "stale local" || d.Problem == nil || d.Problem.HTTPStatus != 503 || !d.Problem.RetryAt.Equal(retry) || d.Document.RefreshError == "" || f.count() != 0 {
		t.Fatalf("stale: %+v %v calls=%d", d, err, f.count())
	}
	stored, _, err := store.GetSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib")
	if err != nil || stored.Status != 0 || stored.Outcome != "transient" {
		t.Fatalf("overlay persisted: %+v %v", stored, err)
	}
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsB, library.LyricsRecord{Document: music.Lyrics{TrackURI: migratedLyricsB, Source: "spotify", Lines: []music.LyricLine{{Text: "native"}}}, Outcome: "success", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r, err = s.Get(t.Context(), music.LYRICS, migratedLyricsB, music.Query{Policy: music.Revalidate})
	if err != nil || r.Value.(music.LyricsDetails).Document.Source != "spotify" || f.count() != 0 {
		t.Fatalf("native success: %+v %v calls=%d", r, err, f.count())
	}
}

type heldSharedFallback struct {
	entered, release chan struct{}
	mu               sync.Mutex
	calls            int
}

func (f *heldSharedFallback) Lyrics(ctx context.Context, track music.Track) (music.Lyrics, error) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.mu.Unlock()
	if n == 1 {
		close(f.entered)
		select {
		case <-f.release:
		case <-ctx.Done():
			return music.Lyrics{}, ctx.Err()
		}
	}
	return music.Lyrics{}, &music.LyricsHTTPError{Status: 429, RetryAfter: 5 * time.Minute}
}
func (f *heldSharedFallback) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }
func TestSharedLyricsCooldownConcurrentAdmission(t *testing.T) {
	s, store, native, _ := sharedLyricsFixture(t)
	p := &heldSharedFallback{entered: make(chan struct{}), release: make(chan struct{})}
	s.EnableLyricsFallback(p)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var once sync.Once
	unblock := func() { once.Do(func() { close(p.release) }) }
	defer unblock()
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { _, err := s.Lyrics(ctx, migratedLyricsA); first <- err }()
	select {
	case <-p.entered:
	case <-ctx.Done():
		t.Fatal("A did not enter fallback")
	}
	go func() { _, err := s.Lyrics(ctx, migratedLyricsB); second <- err }()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for native.count() < 2 {
		select {
		case <-deadline.C:
			unblock()
			cancel()
			<-first
			<-second
			t.Fatal("B never reached native provider while A held fallback")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if calls := p.count(); calls != 1 {
		unblock()
		cancel()
		<-first
		<-second
		t.Fatalf("B entered fallback early: %d", calls)
	}
	unblock()
	for _, done := range []chan error{first, second} {
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("fallback did not join")
		}
	}
	if p.count() != 1 || native.count() != 2 {
		t.Fatalf("wire calls=%d native=%d", p.count(), native.count())
	}
	sharedGate(t, store, 429, time.Now().Add(-time.Second))
}

type cancelingSharedFallback struct{ cancel context.CancelFunc }

func (f cancelingSharedFallback) Lyrics(_ context.Context, _ music.Track) (music.Lyrics, error) {
	f.cancel()
	return music.Lyrics{}, &music.LyricsHTTPError{Status: 429, RetryAfter: 5 * time.Minute}
}
func TestSharedLyricsCooldownKnownHTTPAfterCallerCancellation(t *testing.T) {
	s, store, _, _ := sharedLyricsFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.EnableLyricsFallback(cancelingSharedFallback{cancel: cancel})
	_, err := s.Lyrics(ctx, migratedLyricsA)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled publication: %v", err)
	}
	sharedGate(t, store, 429, time.Now())
	record, found, err := store.GetSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib")
	if err != nil || found && record.Outcome == "success" {
		t.Fatalf("published canceled success: %+v found=%v err=%v", record, found, err)
	}
}
