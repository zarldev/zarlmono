package service_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func TestLyricsQueuePressureIsRetryableNotMissingLyrics(t *testing.T) {
	s, _, e := newMigrationLyricsFixture(t)
	e.mu.Lock()
	e.entered = make(chan struct{}, 64)
	e.release = make(chan struct{})
	e.mu.Unlock()
	var once sync.Once
	unblock := func() { once.Do(func() { close(e.release) }) }
	t.Cleanup(unblock)
	finished := make(chan struct{}, 64)
	ctx := t.Context()
	for i := range 64 {
		uri := fmt.Sprintf("spotify:track:%022d", i+100)
		go func() { defer func() { finished <- struct{}{} }(); _, _ = s.Lyrics(ctx, uri) }()
	}
	for range 64 {
		select {
		case <-e.entered:
		case <-time.After(3 * time.Second):
			t.Fatal("64 public lyrics requests did not occupy shared capacity")
		}
	}
	_, err := s.Lyrics(t.Context(), migratedLyricsA)
	if !errors.Is(err, operations.ErrQueueFull) {
		t.Fatalf("queue pressure must be retryable, not missing lyrics: %v", err)
	}
	if e.count() != 64 {
		t.Fatalf("full queue started an extra provider request: %d", e.count())
	}
	unblock()
	for range 64 {
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
			t.Fatal("occupied request did not finish")
		}
	}
}
