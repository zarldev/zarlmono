package service_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

const (
	migratedLyricsA = "spotify:track:0123456789012345678901"
	migratedLyricsB = "spotify:track:0123456789012345678902"
)

type migrationLyricsEngine struct {
	*fixtureEngine
	mu      sync.Mutex
	value   music.Lyrics
	failure error
	calls   int
	entered chan struct{}
	release chan struct{}
}

func (e *migrationLyricsEngine) Lyrics(ctx context.Context, _ string) (music.Lyrics, error) {
	e.mu.Lock()
	e.calls++
	value, failure, entered, release := e.value, e.failure, e.entered, e.release
	e.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return music.Lyrics{}, ctx.Err()
		}
	}
	return value, failure
}

func (e *migrationLyricsEngine) count() int { e.mu.Lock(); defer e.mu.Unlock(); return e.calls }
func (e *migrationLyricsEngine) respond(value music.Lyrics, failure error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.value, e.failure = value, failure
}

type migrationFallback struct {
	mu      sync.Mutex
	value   music.Lyrics
	failure error
	calls   int
}

func (f *migrationFallback) Lyrics(_ context.Context, _ music.Track) (music.Lyrics, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.value, f.failure
}
func (f *migrationFallback) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

func newMigrationLyricsFixture(t *testing.T) (*service.Service, *library.Store, *migrationLyricsEngine) {
	t.Helper()
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "lyrics.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	e := &migrationLyricsEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Track: music.Track{URI: migratedLyricsA, Title: "Title", Artist: "Artist", DurationMS: 120000}}}, value: music.Lyrics{TrackURI: migratedLyricsA, Synced: true, Language: "en", Lines: []music.LyricLine{{StartMS: 20, EndMS: 50, Text: "MiXeD CaSe"}}}}
	s := service.New(t.Context(), store, e, dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, store, e
}
