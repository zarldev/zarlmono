package service_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestGetAlbumConcurrentColdSingleFlight(t *testing.T) {
	testContext := t.Context()
	s := newServiceFixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	s.engine.resolve = func(ctx context.Context, id string) (music.Playlist, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
			return externalAlbumFixture(), nil
		case <-ctx.Done():
			return music.Playlist{}, ctx.Err()
		}
	}
	const n = 8
	var wg sync.WaitGroup
	errors := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.Get(testContext, music.ALBUM, externalAlbum, music.Query{Parts: music.Metadata | music.Tracks})
			if err == nil && len(r.Value.(music.Album).Tracks) != 1 {
				err = music.ErrInvalidRef
			}
			errors <- err
		}()
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("provider not called")
	}
	close(release)
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	if s.engine.calls.Load() != 1 {
		t.Fatalf("cold requests: %d", s.engine.calls.Load())
	}
}
