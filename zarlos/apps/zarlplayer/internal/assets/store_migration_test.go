package assets_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func TestStoreCoalescesSharedArtworkAndDiskRestart(t *testing.T) {
	testContext := t.Context()
	data := fixturePNG(t)
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return fixtureResponse(data), nil
	})
	dir := t.TempDir()
	s, e := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if e != nil {
		t.Fatal(e)
	}
	id := "https://i.scdn.co/image/coalesce"
	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			art, _, _, err := s.Get(testContext, id, false)
			if err != nil || !bytes.Equal(art.PNG, data) {
				t.Errorf("coalesced art: %v", err)
			}
		}()
	}
	<-started
	time.Sleep(10 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("duplicate CDN calls: %d", calls.Load())
	}
	_, layer, _, e := s.Get(testContext, id, false)
	if e != nil || layer != music.Memory {
		t.Fatalf("memory: %s %v", layer, e)
	}
	s.Close()
	reopened, e := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	_, layer, _, e = reopened.Get(testContext, id, true)
	if e != nil || layer != music.Local || calls.Load() != 1 {
		t.Fatalf("reopen disk: %s %v calls=%d", layer, e, calls.Load())
	}
}
func TestStoreCanceledOwnerAllowsWaitingRetry(t *testing.T) {
	testContext := t.Context()
	data := fixturePNG(t)
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			return fixtureResponse(data), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
	manager := operations.New(testContext, 64)
	defer manager.Close()
	s, e := assets.NewWithConfig(testContext, t.TempDir(), music.ArtworkPolicy{}, rt, assets.Config{Operations: manager})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(testContext)
	defer cancel()
	id := "https://i.scdn.co/image/retry"
	owner := make(chan error, 1)
	waiter := make(chan error, 1)
	go func() { _, _, _, err := s.Get(ctx, id, false); owner <- err }()
	<-started
	go func() {
		a, _, _, err := s.Get(testContext, id, false)
		if err == nil && len(a.PNG) == 0 {
			err = errors.New("missing retry pixels")
		}
		waiter <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for manager.Waiters("artwork\x00"+id) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if manager.Waiters("artwork\x00"+id) != 2 {
		t.Fatal("waiter did not join")
	}
	cancel()
	close(release)
	if err := <-owner; !errors.Is(err, context.Canceled) {
		t.Fatalf("owner: %v", err)
	}
	select {
	case err := <-waiter:
		if err != nil {
			t.Fatalf("retry: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter blocked")
	}
	if calls.Load() != 1 {
		t.Fatalf("shared CDN count: %d", calls.Load())
	}
}
func TestStoreCloseJoinsBlockedFetchAndWaiter(t *testing.T) {
	testContext := t.Context()
	started := make(chan struct{})
	var once sync.Once
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		once.Do(func() { close(started) })
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	manager := operations.New(testContext, 64)
	defer manager.Close()
	s, e := assets.NewWithConfig(testContext, t.TempDir(), music.ArtworkPolicy{}, rt, assets.Config{Operations: manager})
	if e != nil {
		t.Fatal(e)
	}
	id := "https://i.scdn.co/image/close"
	results := make(chan error, 2)
	go func() { _, _, _, err := s.Get(testContext, id, false); results <- err }()
	<-started
	go func() { _, _, _, err := s.Get(testContext, id, false); results <- err }()
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close failed to join")
	}
	for range 2 {
		select {
		case err := <-results:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("after Close: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("caller blocked")
		}
	}
}
func TestStoreDiskBudgetPreservesWarmCachedCover(t *testing.T) {
	testContext := t.Context()
	data := fixturePNG(t)
	dir := t.TempDir()
	var calls atomic.Int32
	rt := transportFunc(func(r *http.Request) (*http.Response, error) { calls.Add(1); return fixtureResponse(data), nil })
	p := music.ArtworkPolicy{MaxBytes: 16 << 20, MaxEntries: 2}
	s, e := assets.New(testContext, dir, p, rt)
	if e != nil {
		t.Fatal(e)
	}
	urls := []string{"https://i.scdn.co/image/one", "https://i.scdn.co/image/two", "https://i.scdn.co/image/three"}
	for _, u := range urls {
		if _, _, _, err := s.Get(testContext, u, false); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	entries, e := os.ReadDir(filepath.Join(dir, "artwork"))
	if e != nil {
		t.Fatal(e)
	}
	images := 0
	var storedBytes int64
	for _, file := range entries {
		info, err := file.Info()
		if err != nil {
			t.Fatal(err)
		}
		storedBytes += info.Size()
		switch {
		case filepath.Ext(file.Name()) == ".img":
			images++
			if _, err := os.Stat(strings.TrimSuffix(filepath.Join(dir, "artwork", file.Name()), ".img") + ".meta.json"); err != nil {
				t.Fatal("retained image is missing prepared metadata", err)
			}
		case strings.HasSuffix(file.Name(), ".meta.json"):
			imageName := strings.TrimSuffix(file.Name(), ".meta.json") + ".img"
			if _, err := os.Stat(filepath.Join(dir, "artwork", imageName)); err != nil {
				t.Fatal("orphan prepared metadata", err)
			}
		default:
			t.Fatalf("unexpected cache artifact %s", file.Name())
		}
	}
	if images != 2 || storedBytes > p.MaxBytes {
		t.Fatalf("asset budget: %d images, %d bytes", images, storedBytes)
	}
	reopened, e := assets.New(testContext, dir, p, rt)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	if _, layer, _, err := reopened.Get(testContext, urls[2], true); err != nil || layer != music.Local || calls.Load() != 3 {
		t.Fatalf("warm disk: %s %v CDN=%d", layer, err, calls.Load())
	}
}

func TestStoreMemoryLRUAndNegativeResult(t *testing.T) {
	testContext := t.Context()
	data := fixturePNG(t)
	var calls atomic.Int32
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Path == "/image/error" {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: ioNopCloser{bytes.NewReader(nil)}, Header: make(http.Header)}, nil
		}
		return fixtureResponse(data), nil
	})
	s, e := assets.New(testContext, "", music.ArtworkPolicy{}, rt)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx := testContext
	first := "https://i.scdn.co/image/0"
	for i := range 64 {
		id := "https://i.scdn.co/image/" + strconv.Itoa(i)
		if _, _, _, e := s.Get(ctx, id, false); e != nil {
			t.Fatal(e)
		}
	}
	_, layer, _, e := s.Get(ctx, first, false)
	if e != nil || layer != music.Memory {
		t.Fatalf("touched entry: %s %v", layer, e)
	}
	if _, _, _, e = s.Get(ctx, "https://i.scdn.co/image/64", false); e != nil {
		t.Fatal(e)
	}
	_, layer, _, e = s.Get(ctx, "https://i.scdn.co/image/1", false)
	if e != nil || layer != music.Provider {
		t.Fatalf("evicted entry: %s %v", layer, e)
	}
	bad := "https://i.scdn.co/image/error"
	if _, _, _, e = s.Get(ctx, bad, false); e == nil {
		t.Fatal("missing failure")
	}
	before := calls.Load()
	if a, layer, _, e := s.Get(ctx, bad, false); e == nil || len(a.PNG) != 0 || layer != music.Memory || calls.Load() != before {
		t.Fatalf("negative memory: %s %v CDN=%d", layer, e, calls.Load())
	}
}
