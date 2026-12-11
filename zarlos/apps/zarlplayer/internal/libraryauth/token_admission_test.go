package libraryauth_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

type admissionStore struct {
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
	raw     string
	calls   atomic.Int32
}

func (s *admissionStore) Lookup(ctx context.Context, _ string) (string, error) {
	s.calls.Add(1)
	if s.entered != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-s.release // Intentionally ignores cancellation; Close must not wait for the backend.
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.raw, nil
}
func (s *admissionStore) Store(_ context.Context, _, raw string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw = raw
	return nil
}
func (s *admissionStore) saved() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.raw
}

var _ keyring.Backend = (*admissionStore)(nil)

type admissionTransport func(*http.Request) (*http.Response, error)

func (f admissionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func admissionResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func admissionGrant(expiry time.Time) string {
	b, _ := json.Marshal(map[string]any{
		"version": 1, "client_id": libraryauth.DefaultClientID, "native_account": "user",
		"api_account_id": "user", "user_id": "user", "access_token": "private-access",
		"refresh_token": "private-refresh", "expires_at": expiry,
		"scope": "user-library-read user-follow-read",
	})
	return string(b)
}

func admissionClient(t *testing.T, store keyring.Backend, transport admissionTransport) *libraryauth.Client {
	t.Helper()
	c, err := libraryauth.New(libraryauth.Config{Profile: "test-profile", Store: store, HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestTokenAdmissionCancellationAndCloseDuringLookup(t *testing.T) {
	s := &admissionStore{entered: make(chan struct{}, 1), release: make(chan struct{}), raw: admissionGrant(time.Now().Add(time.Hour))}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(s.release) }) }
	defer release()
	c := admissionClient(t, s, func(*http.Request) (*http.Response, error) {
		t.Error("unexpected HTTP request")
		return admissionResponse(500, ""), nil
	})
	owner := make(chan error, 1)
	requestCtx := t.Context()
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); owner <- err }()
	select {
	case <-s.entered:
	case <-time.After(time.Second):
		t.Fatal("lookup did not start")
	}
	ctx, cancel := context.WithCancel(t.Context())
	waiter := make(chan error, 1)
	go func() { _, err := c.DiscoverSaved(ctx, "user", "albums"); waiter <- err }()
	cancel()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("waiting read did not cancel promptly")
	}
	closeWaiter := make(chan error, 1)
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); closeWaiter <- err }()
	closed := make(chan struct{})
	go func() { _ = c.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(50 * time.Millisecond):
		t.Fatal("Close waited for keyring")
	}
	select {
	case err := <-closeWaiter:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, libraryauth.ErrConfig) {
			t.Fatal(err)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("Close did not cancel read waiter")
	}
	if s.calls.Load() != 1 {
		t.Fatalf("extra lookup: %d", s.calls.Load())
	}
	release()
	select {
	case err := <-owner:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("owner did not exit")
	}
	if c.Status() != "closed" {
		t.Fatal(c.Status())
	}
}

func TestTokenAdmissionRefreshCoalescesAndCancelWaiter(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var refresh atomic.Int32
	s := &admissionStore{raw: admissionGrant(time.Now().Add(-time.Minute))}
	c := admissionClient(t, s, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/token":
			refresh.Add(1)
			entered <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return admissionResponse(200, `{"access_token":"rotated-access","refresh_token":"rotated-refresh","token_type":"Bearer","expires_in":3600,"scope":"user-library-read user-follow-read"}`), nil
		case "/v1/me":
			return admissionResponse(200, `{"id":"user","account_id":"user"}`), nil
		case "/v1/me/albums":
			if got := r.Header.Get("Authorization"); got != "Bearer rotated-access" {
				t.Errorf("read bearer: %q", got)
			}
			return admissionResponse(200, `{"items":[],"next":null}`), nil
		default:
			t.Errorf("unexpected URL %s", r.URL)
			return admissionResponse(500, ""), nil
		}
	})
	first := make(chan error, 1)
	requestCtx := t.Context()
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); first <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("refresh did not begin")
	}
	ctx, cancel := context.WithCancel(t.Context())
	waiter := make(chan error, 1)
	go func() { _, err := c.DiscoverSaved(ctx, "user", "albums"); waiter <- err }()
	cancel()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("waiter blocked")
	}
	remaining := make(chan error, 1)
	go func() { _, err := c.DiscoverSaved(requestCtx, "user", "albums"); remaining <- err }()
	unblock()
	select {
	case err := <-first:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("owner blocked")
	}
	select {
	case err := <-remaining:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("remaining waiter blocked")
	}
	if refresh.Load() != 1 {
		t.Fatalf("refresh calls: %d", refresh.Load())
	}
	var saved struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal([]byte(s.saved()), &saved); err != nil || saved.RefreshToken != "rotated-refresh" {
		t.Fatalf("rotation not persisted: %v, %q", err, saved.RefreshToken)
	}
}
