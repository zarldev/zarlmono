package libraryauth_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

const emptySavedAlbums = `{"items":[],"next":null}`

// heldBody keeps the public read in progress until the test releases the response.
type heldBody struct {
	release <-chan struct{}
	closed  chan struct{}
	once    sync.Once
	reader  *strings.Reader
}

func (b *heldBody) Read(p []byte) (int, error) {
	<-b.release
	return b.reader.Read(p)
}
func (b *heldBody) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

func TestRequestGateBodyLifetimeAndCancellation(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	entered := make(chan struct{})
	body := &heldBody{release: release, closed: make(chan struct{}), reader: strings.NewReader(emptySavedAlbums)}
	c := imageClient(t, func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(entered)
			r := imageResponse(200, "")
			r.Body = body
			return r, nil
		}
		return imageResponse(200, emptySavedAlbums), nil
	})
	first := make(chan error, 1)
	requestCtx := t.Context()
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); first <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first request did not enter transport")
	}
	ctx, cancel := context.WithCancel(t.Context())
	queued := make(chan error, 1)
	go func() { _, err := c.DiscoverSaved(ctx, "user", "albums"); queued <- err }()
	cancel()
	if err := <-queued; !errors.Is(err, context.Canceled) {
		t.Fatalf("wait cancellation: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("request entered transport while body open")
	}
	releaseOnce.Do(func() { close(release) })
	if err := <-first; err != nil {
		t.Fatalf("first read: %v", err)
	}
	<-body.closed
	start := time.Now()
	items, err := c.DiscoverSaved(t.Context(), "user", "albums")
	if err != nil || len(items) != 0 || calls.Load() != 2 || time.Since(start) < 800*time.Millisecond {
		t.Fatalf("pacing or release: items=%v err=%v calls=%d elapsed=%v", items, err, calls.Load(), time.Since(start))
	}
}

func TestRequestGateCooldownAndClose(t *testing.T) {
	var calls atomic.Int32
	c := imageClient(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		r := imageResponse(429, "private")
		r.Header.Set("Retry-After", "172800")
		return r, nil
	})
	_, first := c.DiscoverSaved(t.Context(), "user", "albums")
	var server *libraryauth.HTTPError
	if !errors.As(first, &server) || server.FromCooldown || server.Status != 429 {
		t.Fatalf("server status: %v", first)
	}
	queued := make(chan error, 1)
	requestCtx := t.Context()
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); queued <- err }()
	select {
	case err := <-queued:
		var h *libraryauth.HTTPError
		if !errors.As(err, &h) || !h.FromCooldown || h.Status != 429 || h.Operation != "saved albums" || h.RetryAfter < 24*time.Hour || !h.RetryAt.Equal(server.RetryAt) {
			t.Fatalf("cooldown: %v %+v", err, h)
		}
	case <-time.After(time.Second):
		t.Fatal("queued request slept through cooldown")
	}
	if calls.Load() != 1 {
		t.Fatal("queued request reached transport")
	}
	_ = c.Close()
	_ = c.Close()
	if c.Status() != "closed" {
		t.Fatal(c.Status())
	}
	if _, err := c.DiscoverSaved(t.Context(), "user", "albums"); !errors.Is(err, libraryauth.ErrConfig) {
		t.Fatalf("closed client: %v", err)
	}
}

func TestRequestGateCloseCancelsActiveAndWaiters(t *testing.T) {
	entered := make(chan struct{})
	var calls atomic.Int32
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	first := make(chan error, 1)
	requestCtx := t.Context()
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); first <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("active request did not start")
	}
	second := make(chan error, 1)
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); second <- err }()
	done := make(chan struct{})
	go func() { _ = c.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close blocked")
	}
	for _, result := range []<-chan error{first, second} {
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) && !errors.Is(err, libraryauth.ErrConfig) {
				t.Fatalf("request not canceled: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("request did not exit after Close")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("waiter entered transport: %d calls", calls.Load())
	}
}

func TestRequestGateDefaultInterval(t *testing.T) {
	var calls atomic.Int32
	c := imageClient(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return imageResponse(200, emptySavedAlbums), nil
	})
	if _, err := c.DiscoverSaved(t.Context(), "user", "albums"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := c.DiscoverSaved(t.Context(), "user", "albums"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || time.Since(start) < 800*time.Millisecond {
		t.Fatalf("default pacing: calls=%d elapsed=%v", calls.Load(), time.Since(start))
	}
}
