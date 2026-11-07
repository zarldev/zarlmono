package playback

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Per-profile/service-host cooldowns survive restart. There is no retry loop,
// no identity rotation, and no shortening of a server's Retry-After deadline.
type cooldownTransport struct {
	base  http.RoundTripper
	mu    sync.Mutex
	until time.Time // compatibility with focused tests / broad fallback
	hosts map[string]time.Time
	dir   string
	wire  chan struct{}
	owner context.Context
}

// NewCooldownTransport wraps a provider transport with per-host Retry-After gating.
// dir enables persistence across engine restarts; an empty dir keeps only memory state.
func NewCooldownTransport(base http.RoundTripper, dir string) *cooldownTransport {
	return newPersistentCooldownTransport(base, dir)
}

// NewOwnedCooldownTransport links foreground requests to the engine's lifetime.
// Closing a response body releases its request's cancellation registration.
func NewOwnedCooldownTransport(owner context.Context, base http.RoundTripper, dir string) *cooldownTransport {
	t := NewCooldownTransport(base, dir)
	t.owner = owner
	return t
}

func newPersistentCooldownTransport(base http.RoundTripper, dir string) *cooldownTransport {
	t := &cooldownTransport{base: base, dir: dir, hosts: map[string]time.Time{}, wire: make(chan struct{}, 1)}
	if dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, "cooldowns.json")); err == nil && len(b) < 16384 {
			_ = json.Unmarshal(b, &t.hosts)
			if t.hosts == nil {
				t.hosts = map[string]time.Time{}
			}
		}
	}
	return t
}
func (t *cooldownTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cleanup := func() {}
	if t.owner != nil {
		linked, cancel := context.WithCancel(req.Context())
		stop := context.AfterFunc(t.owner, cancel)
		cleanup = func() { stop(); cancel() }
		req = req.WithContext(linked)
	}
	response, err := t.exchange(req)
	if err != nil {
		cleanup()
		return nil, err
	}
	if t.owner != nil {
		response.Body = &ownedBody{ReadCloser: response.Body, cleanup: cleanup}
	}
	return response, nil
}
func (t *cooldownTransport) exchange(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	for {
		t.mu.Lock()
		deadline := t.hosts[host]
		if t.until.After(deadline) {
			deadline = t.until
		}
		t.mu.Unlock()
		if delay := time.Until(deadline); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-req.Context().Done():
				timer.Stop()
				return nil, req.Context().Err()
			}
		}
		select {
		case t.wire <- struct{}{}:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		t.mu.Lock()
		updated := t.hosts[host]
		if t.until.After(updated) {
			updated = t.until
		}
		t.mu.Unlock()
		if time.Now().Before(updated) {
			<-t.wire
			continue
		}
		response, err := t.base.RoundTrip(req)
		if err == nil && response.StatusCode == http.StatusTooManyRequests {
			deadline := time.Now().Add(retryDelay(response.Header.Get("Retry-After")))
			t.mu.Lock()
			if deadline.After(t.hosts[host]) {
				t.hosts[host] = deadline
			}
			for key, until := range t.hosts {
				if time.Now().After(until) {
					delete(t.hosts, key)
				}
			}
			if t.dir != "" {
				if b, e := json.Marshal(t.hosts); e == nil {
					_ = atomicSecret(t.dir, "cooldowns.json", b)
				}
			}
			t.mu.Unlock()
		}
		<-t.wire
		return response, err
	}
}
func retryDelay(value string) time.Duration {
	const fallback = 10 * time.Second
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds <= 0 {
			return fallback
		}
		// Saturate only at the representable duration boundary, not an arbitrary2m cap.
		const maximum = time.Duration(1<<63 - 1)
		if seconds > int64(maximum/time.Second) {
			return maximum
		}
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		if wait := time.Until(date); wait > 0 {
			return wait
		}
	}
	return fallback
}

var _ http.RoundTripper = (*cooldownTransport)(nil)

type ownedBody struct {
	io.ReadCloser
	once    sync.Once
	cleanup func()
}

func (b *ownedBody) Close() error { err := b.ReadCloser.Close(); b.once.Do(b.cleanup); return err }
func (t *cooldownTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}
