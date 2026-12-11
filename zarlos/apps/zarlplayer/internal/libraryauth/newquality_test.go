package libraryauth_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

type imageStore struct{ grants map[string]string }

func (s *imageStore) Lookup(_ context.Context, key string) (string, error) {
	if grant, ok := s.grants[key]; ok {
		return grant, nil
	}
	return "", keyring.ErrNotFound
}
func (s *imageStore) Store(_ context.Context, key, grant string) error {
	s.grants[key] = grant
	return nil
}

func imageClient(t *testing.T, fn func(*http.Request) (*http.Response, error)) *libraryauth.Client {
	t.Helper()
	store := &imageStore{grants: make(map[string]string)}
	c, err := libraryauth.New(libraryauth.Config{
		Profile: "test-profile", Store: store,
		HTTPClient: &http.Client{Transport: imageTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	sum := sha256.Sum256([]byte("user"))
	key := filepath.Join("test-profile", "library-oauth", libraryauth.DefaultClientID, hex.EncodeToString(sum[:]))
	grant, err := json.Marshal(map[string]any{
		"version": 1, "client_id": libraryauth.DefaultClientID, "native_account": "user",
		"api_account_id": "user", "user_id": "user", "access_token": "private-access",
		"refresh_token": "private-refresh", "expires_at": time.Now().Add(time.Hour),
		"scope": "user-library-read user-follow-read",
	})
	if err != nil {
		t.Fatal(err)
	}
	store.grants[key] = string(grant)
	return c
}

type imageTransport func(*http.Request) (*http.Response, error)

func (f imageTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func imageResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestBestProviderImage(t *testing.T) {
	const base = "https://i.scdn.co/image/"
	for _, tc := range []struct {
		name, payload, want string
	}{
		{"unsorted", `[{"url":"https://i.scdn.co/image/64","width":64,"height":64},{"url":"https://i.scdn.co/image/640","width":640,"height":640},{"url":"https://i.scdn.co/image/300","width":300,"height":300}]`, base + "640"},
		{"unsafe high quality", `[{"url":"https://evil.test/big","width":1000,"height":1000},{"url":"https://i.scdn.co/image/640","width":640,"height":640}]`, base + "640"},
		{"unknown fallback", `[{"url":"https://i.scdn.co/image/first"},{"url":"https://i.scdn.co/image/second","width":null,"height":null}]`, base + "first"},
		{"known outranks unknown", `[{"url":"https://i.scdn.co/image/unknown"},{"url":"https://i.scdn.co/image/300","width":300,"height":300}]`, base + "300"},
		{"tie stable", `[{"url":"https://i.scdn.co/image/first","width":640,"height":640},{"url":"https://i.scdn.co/image/second","width":640,"height":640}]`, base + "first"},
		{"invalid and oversized", `[{"url":"https://i.scdn.co/image/negative","width":-1,"height":640},{"url":"https://i.scdn.co/image/partial","width":640},{"url":"https://i.scdn.co/image/too-wide","width":2049,"height":10},{"url":"https://i.scdn.co/image/too-many-pixels","width":2048,"height":2048},{"url":"https://i.scdn.co/image/valid","width":300,"height":300}]`, base + "valid"},
		{"all oversized", `[{"url":"https://i.scdn.co/image/oversized","width":2048,"height":2048}]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := imageClient(t, func(*http.Request) (*http.Response, error) {
				return imageResponse(http.StatusOK, `{"items":[{"added_at":"2025-01-02T03:04:05Z","album":{"id":"A","name":"Record","images":`+tc.payload+`}}],"next":null}`), nil
			})
			items, err := c.DiscoverSaved(t.Context(), "user", "albums")
			if err != nil || len(items) != 1 || items[0].ImageURL != tc.want {
				t.Fatalf("items=%+v err=%v want image=%q", items, err, tc.want)
			}
		})
	}
}

func TestSavedImageQualityKeepsNamesAndRequests(t *testing.T) {
	calls := 0
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/v1/me/albums" {
			t.Errorf("unexpected request %s", r.URL)
			return imageResponse(http.StatusInternalServerError, ""), nil
		}
		return imageResponse(http.StatusOK, `{"items":[{"added_at":"2025-01-02T03:04:05Z","album":{"id":"A","name":"夜の唱片","artists":[{"id":"X","name":"歌手"}],"images":[{"url":"https://i.scdn.co/image/small","width":64,"height":64},{"url":"https://i.scdn.co/image/large","width":640,"height":640}]}}],"next":null}`), nil
	})
	items, err := c.DiscoverSaved(t.Context(), "user", "albums")
	if err != nil || len(items) != 1 || items[0].Name != "夜の唱片" || items[0].ImageURL != "https://i.scdn.co/image/large" || calls != 1 {
		t.Fatalf("items=%+v err=%v requests=%d", items, err, calls)
	}
}
