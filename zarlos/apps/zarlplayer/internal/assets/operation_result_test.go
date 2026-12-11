package assets_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// pauseResultContext holds joiners after the operation completes while later
// requests evict their artwork from the memory cache.
type pauseResultContext struct {
	context.Context
	done    <-chan struct{}
	entered chan<- struct{}
	resume  <-chan struct{}
}

func (c pauseResultContext) Err() error {
	select {
	case <-c.done:
		select {
		case c.entered <- struct{}{}:
		default:
		}
		<-c.resume
	default:
	}
	return c.Context.Err()
}

func TestJoinedArtworkRetainsPositiveResultAfterEviction(t *testing.T) {
	for _, persistFailure := range []bool{false, true} {
		name := "evicted"
		if persistFailure {
			name = "persist-failed-and-evicted"
		}
		t.Run(name, func(t *testing.T) {
			testContext := t.Context()
			const joiners = 16
			id := "https://i.scdn.co/image/operation-result"
			data := artworkBytes(t)
			dir := ""
			if persistFailure {
				dir = t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "artwork"), []byte("blocked"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			started, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			defer releaseOnce.Do(func() { close(release) })
			var calls atomic.Int32
			rt := transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() == id {
					if calls.Add(1) == 1 {
						close(started)
					}
					select {
					case <-release:
					case <-req.Context().Done():
						return nil, req.Context().Err()
					}
				}
				return &http.Response{StatusCode: http.StatusOK, Body: ioNopCloser{bytes.NewReader(data)}, Header: make(http.Header)}, nil
			})
			manager := operations.New(testContext, 64)
			defer manager.Close()
			s, err := assets.NewWithConfig(testContext, dir, music.ArtworkPolicy{}, rt, assets.Config{Operations: manager, NetworkQuietPeriod: time.Nanosecond})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			type outcome struct {
				art   music.Artwork
				layer music.Layer
				at    time.Time
				err   error
			}
			results := make(chan outcome, joiners+1)
			go func() {
				a, l, at, err := s.Get(testContext, id, false)
				results <- outcome{a, l, at, err}
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("provider did not start")
			}
			// A separate lease supplies the public completion signal for the
			// same shared operation, without inspecting the store's result slots.
			lease, err := manager.Acquire(testContext, "artwork\x00"+id, operations.Policy{}, false, func(context.Context) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			done := lease.Done()
			entered := make(chan struct{}, joiners)
			resume := make(chan struct{})
			var resumeOnce sync.Once
			defer resumeOnce.Do(func() { close(resume) })
			for range joiners {
				go func() {
					a, l, at, err := s.Get(pauseResultContext{testContext, done, entered, resume}, id, false)
					results <- outcome{a, l, at, err}
				}()
			}
			deadline := time.Now().Add(3 * time.Second)
			for manager.Waiters("artwork\x00"+id) < joiners+2 {
				if time.Now().After(deadline) {
					t.Fatalf("only %d joined", manager.Waiters("artwork\x00"+id)-2)
				}
				runtime.Gosched()
			}
			releaseOnce.Do(func() { close(release) })
			for range joiners {
				select {
				case <-entered:
				case <-time.After(3 * time.Second):
					t.Fatal("joiner did not reach completed result")
				}
			}
			lease.Release()
			// Fill the 64-entry memory cache, evicting the original result.
			for i := range 65 {
				if _, _, _, err := s.Get(testContext, fmt.Sprintf("https://i.scdn.co/image/evict-%d", i), false); persistFailure != errors.Is(err, assets.ErrPersist) {
					t.Fatalf("eviction %d: %v", i, err)
				}
			}
			resumeOnce.Do(func() { close(resume) })
			for i := 0; i <= joiners; i++ {
				select {
				case got := <-results:
					if got.art.ID != id || !bytes.Equal(got.art.PNG, data) || got.layer != music.Provider || got.at.IsZero() || (persistFailure && !errors.Is(got.err, assets.ErrPersist)) || (!persistFailure && got.err != nil) {
						t.Fatalf("result %d: art=%q layer=%s at=%v err=%v", i, got.art.ID, got.layer, got.at, got.err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("Get did not return")
				}
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("provider calls = %d", got)
			}
			// A later fetch for the evicted URL must work after every lease exits.
			if _, _, _, err := s.Get(testContext, id, false); persistFailure != errors.Is(err, assets.ErrPersist) {
				t.Fatalf("later fetch: %v", err)
			}
		})
	}
}
