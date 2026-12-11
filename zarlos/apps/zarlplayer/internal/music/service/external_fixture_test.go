package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

// serviceFixture owns the actual persisted library, playback engine, and service lifetime.
type serviceFixture struct {
	*service.Service
	store  *library.Store
	engine *fixtureEngine
	dir    string
}

type fixtureEngine struct {
	mu              sync.Mutex
	state           music.Playback
	fail            bool
	closed          bool
	resolve         func(context.Context, string) (music.Playlist, error)
	calls           atomic.Int32
	snapshotEntered chan struct{}
	snapshotRelease chan struct{}
	closeObserved   chan struct{}
}

func (e *fixtureEngine) Connect(context.Context, string, func(music.AuthCode)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.Ready = true
	e.state.Account = "a"
	return nil
}
func (e *fixtureEngine) Snapshot() music.Playback {
	e.mu.Lock()
	entered, release := e.snapshotEntered, e.snapshotRelease
	e.mu.Unlock()
	if release != nil {
		entered <- struct{}{}
		<-release
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}
func (e *fixtureEngine) Play(ctx context.Context, track music.Track) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fail {
		return errors.New("test playback failure")
	}
	e.state.Track = track
	e.state.PositionMS = 0
	e.state.Playing = true
	e.state.Ended = false
	e.state.Generation++
	return ctx.Err()
}
func (e *fixtureEngine) Pause(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.Playing = false
	return nil
}
func (e *fixtureEngine) Resume(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.Playing = true
	return nil
}
func (e *fixtureEngine) Seek(_ context.Context, pos int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.PositionMS = pos
	return nil
}
func (e *fixtureEngine) SetVolume(_ context.Context, volume int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state.Volume = volume
	return nil
}
func (e *fixtureEngine) Resolve(ctx context.Context, id string) (music.Playlist, error) {
	e.calls.Add(1)
	if e.resolve != nil {
		return e.resolve(ctx, id)
	}
	return music.Playlist{}, errors.New("no live provider in tests")
}
func (e *fixtureEngine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.state.Playing = false
	if e.closeObserved != nil {
		close(e.closeObserved)
		e.closeObserved = nil
	}
	return nil
}

func newServiceFixture(t *testing.T) *serviceFixture {
	t.Helper()
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	engine := &fixtureEngine{state: music.Playback{Ready: true, Account: "a", Volume: 50}}
	s := service.New(t.Context(), store, engine, dir, "a")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return &serviceFixture{Service: s, store: store, engine: engine, dir: dir}
}

const externalAlbum = "spotify:album:0123456789ABCDEFGHIJKL"

func externalAlbumFixture() music.Playlist {
	return music.Playlist{ID: externalAlbum, Name: "Album", Tracks: []music.Track{{URI: "spotify:track:0123456789ABCDEFGHIJKL", Title: "First", ImageURL: "https://image.example/1", AddedAt: time.Unix(100, 0).UTC()}}}
}

func externalTracks() []music.Track {
	return []music.Track{{URI: "a", Title: "A", DurationMS: 10000}, {URI: "b", Title: "B", DurationMS: 10000}, {URI: "c", Title: "C", DurationMS: 10000}}
}
