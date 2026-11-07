package libraryauth_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

func TestReadBoundaryPreservesGateCooldownAndDeadline(t *testing.T) {
	var calls atomic.Int32
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Path != "/v1/artists/"+testArtistID+"/albums" {
			t.Errorf("unexpected provider request: %s", r.URL)
		}
		response := imageResponse(429, "must not be exposed")
		response.Header.Set("Retry-After", "172800")
		return response, nil
	})
	_, first := c.DiscoverArtistAlbumPage(t.Context(), "user", testArtistURI, 0)
	var server *libraryauth.HTTPError
	if !errors.As(first, &server) || server.FromCooldown || !server.RetryAfterPresent || server.RetryAfter != 48*time.Hour || server.Status != 429 {
		t.Fatalf("server response: %v", first)
	}
	_, second := c.DiscoverSaved(t.Context(), "user", "albums")
	var held *libraryauth.HTTPError
	if !errors.As(second, &held) || !held.FromCooldown || !held.RetryAt.Equal(server.RetryAt) || held.Operation != "saved albums" || calls.Load() != 1 {
		t.Fatalf("read boundary lost queued-request status: %v requests=%d", second, calls.Load())
	}
	// A real authorization callback reaches the public token request boundary.
	// The gate must reject it with the same cooldown without sending a token.
	shown := make(chan string, 1)
	auth := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	go func() { auth <- c.Authorize(ctx, "user", func(raw string) { shown <- raw }) }()
	var raw string
	select {
	case raw = <-shown:
	case <-ctx.Done():
		t.Fatalf("authorization URL not shown: %v", ctx.Err())
	}
	endpoint, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	callback, err := url.Parse(endpoint.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatal(err)
	}
	callback.RawQuery = url.Values{"state": {endpoint.Query().Get("state")}, "code": {"test-code"}}.Encode()
	res, err := (&http.Client{Timeout: time.Second}).Get(callback.String())
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("callback status: %d", res.StatusCode)
	}
	select {
	case third := <-auth:
		var token *libraryauth.HTTPError
		if !errors.As(third, &token) || !token.FromCooldown || !token.RetryAt.Equal(server.RetryAt) || token.Operation != "library token" || calls.Load() != 1 {
			t.Fatalf("token boundary lost queued-request status: %v requests=%d", third, calls.Load())
		}
	case <-ctx.Done():
		t.Fatalf("authorization did not return: %v", ctx.Err())
	}
}
