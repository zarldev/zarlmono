package assets_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestBatchPrefetchDedupLatestAndDisk(t *testing.T) {
	testContext := t.Context()
	data := artworkBytes(t)
	var calls atomic.Int32
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusOK, Body: ioNopCloser{bytes.NewReader(data)}, Header: make(http.Header)}, nil
	})
	dir := t.TempDir()
	s, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, b := "https://i.scdn.co/image/a", "https://i.scdn.co/image/b"
	if !s.BatchPrefetch([]string{a, a, b, "https://bogus.invalid/image/c"}) {
		t.Fatal("batch not queued")
	}
	if s.BatchPrefetch([]string{b, a, a}) {
		t.Fatal("same URL set restarted")
	}
	deadline := time.After(3 * time.Second)
	for calls.Load() != 2 {
		select {
		case <-deadline:
			t.Fatalf("only %d artworks warmed", calls.Load())
		case <-time.After(10 * time.Millisecond):
		}
	}
	s.Close()
	next, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if !next.BatchPrefetch([]string{a, b}) {
		t.Fatal("disk batch not queued")
	}
	time.Sleep(300 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("disk hits downloaded: %d", got)
	}
}

func TestLocalOnlyChecksDiskAfterNegative(t *testing.T) {
	testContext := t.Context()
	data := artworkBytes(t)
	var calls atomic.Int32
	rt := transportFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: ioNopCloser{bytes.NewReader(nil)}, Header: make(http.Header)}, nil
	})
	dir := t.TempDir()
	s, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id := "https://i.scdn.co/image/new"
	if _, _, _, err := s.Get(testContext, id, false); err == nil {
		t.Fatal("expected network failure")
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id))))), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id)))), data, 0600); err != nil {
		t.Fatal(err)
	}
	art, layer, _, err := s.Get(testContext, id, true)
	if err != nil || layer != music.Local || len(art.PNG) == 0 || calls.Load() != 1 {
		t.Fatalf("local art=%d layer=%s err=%v calls=%d", len(art.PNG), layer, err, calls.Load())
	}
}

func TestPersistenceFailureKeepsArtwork(t *testing.T) {
	testContext := t.Context()
	data := artworkBytes(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "artwork"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	rt := transportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: ioNopCloser{bytes.NewReader(data)}, Header: make(http.Header)}, nil
	})
	s, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	art, layer, _, err := s.Get(testContext, "https://i.scdn.co/image/unsaved", false)
	if !errors.Is(err, assets.ErrPersist) || layer != music.Provider || len(art.PNG) == 0 {
		t.Fatalf("art=%d layer=%s err=%v", len(art.PNG), layer, err)
	}
}

func TestSupersededBatchClose(t *testing.T) {
	testContext := t.Context()
	started := make(chan struct{}, 1)
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	dir := t.TempDir()
	s, err := assets.New(testContext, dir, music.ArtworkPolicy{}, rt)
	if err != nil {
		t.Fatal(err)
	}
	if !s.BatchPrefetch([]string{"https://i.scdn.co/image/a"}) {
		t.Fatal("first batch")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("download not started")
	}
	if !s.BatchPrefetch([]string{"https://i.scdn.co/image/b"}) {
		t.Fatal("replacement batch")
	}
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("close did not join worker")
	}
	if s.BatchPrefetch([]string{"https://i.scdn.co/image/c"}) {
		t.Fatal("closed store queued work")
	}
}
