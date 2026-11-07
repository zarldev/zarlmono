package libraryauth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

const testScopes = "user-library-read user-follow-read"
const testArtistAlbumGroups = "album,single,compilation"

// The persisted key and JSON are the keyring boundary observed by callers.
type storedGrant struct {
	Version       int       `json:"version"`
	ClientID      string    `json:"client_id"`
	NativeAccount string    `json:"native_account"`
	APIAccountID  string    `json:"api_account_id"`
	UserID        string    `json:"user_id"`
	AccessToken   string    `json:"access_token"`
	RefreshToken  string    `json:"refresh_token"`
	ExpiresAt     time.Time `json:"expires_at"`
	Scope         string    `json:"scope"`
}

func profile(account string) string {
	hash := sha256.Sum256([]byte(account))
	return filepath.Join("test-profile", "library-oauth", libraryauth.DefaultClientID, hex.EncodeToString(hash[:]))
}
func providerResponseError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "invalid provider response")
}

type memory struct {
	mu   sync.Mutex
	data map[string]string
	fail error
}

func (m *memory) Lookup(_ context.Context, p string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return "", m.fail
	}
	s, ok := m.data[p]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return s, nil
}
func (m *memory) Store(_ context.Context, p, s string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.data[p] = s
	return nil
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}
func setup(t *testing.T, fn roundTrip) (*libraryauth.Client, *memory) {
	t.Helper()
	m := &memory{data: map[string]string{}}
	c, e := libraryauth.New(libraryauth.Config{Profile: "test-profile", Store: m, RedirectURI: "http://127.0.0.1/library/oauth/callback", HTTPClient: &http.Client{Transport: fn}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, m
}
func seed(t *testing.T, _ *libraryauth.Client, m *memory, account string, expiry time.Time) {
	t.Helper()
	g := storedGrant{Version: 1, ClientID: libraryauth.DefaultClientID, NativeAccount: account, APIAccountID: account, UserID: account, AccessToken: "private-access", RefreshToken: "private-refresh", ExpiresAt: expiry, Scope: testScopes}
	b, _ := json.Marshal(g)
	m.data[profile(account)] = string(b)
}
func TestPaginationAndMembership(t *testing.T) {
	testContext := t.Context()
	var paths []string
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.String())
		if r.Header.Get("Authorization") != "Bearer private-access" {
			t.Error("missing bearer")
		}
		switch r.URL.Path {
		case "/v1/me/albums":
			if r.URL.Query().Get("offset") == "0" {
				return response(200, `{"items":[{"added_at":"2025-01-02T03:04:05.123456789Z","album":{"id":"A","name":"Record","artists":[{"id":"X","name":"Act"}]}}],"next":"https://api.spotify.com/v1/me/albums?limit=50&offset=50"}`), nil
			}
			return response(200, `{"items":[{"added_at":"2025-01-02T03:04:05Z","album":{"id":"A","name":"Duplicate"}}],"next":null}`), nil
		case "/v1/me/following":
			if r.URL.Query().Get("after") == "" {
				return response(200, `{"artists":{"items":[{"id":"X","name":"Act"}],"cursors":{"after":"X"},"next":"https://api.spotify.com/v1/me/following?type=artist&limit=50&after=X"}}`), nil
			}
			return response(200, `{"artists":{"items":[{"id":"X","name":"Duplicate"},{"id":"Y","name":"Other"}],"next":null}}`), nil
		}
		return response(500, "private body"), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	albums, e := c.DiscoverSaved(testContext, "user", "albums")
	if e != nil || len(albums) != 1 || albums[0].ID != "spotify:album:A" || albums[0].ArtistIDs[0] != "spotify:artist:X" || albums[0].AddedAt.Nanosecond() != 123456789 {
		t.Fatalf("albums %#v %v", albums, e)
	}
	artists, e := c.DiscoverSaved(testContext, "user", "artists")
	if e != nil || len(artists) != 2 {
		t.Fatalf("artists %#v %v", artists, e)
	}
	if len(paths) != 4 {
		t.Fatal(paths)
	}
}
func TestNextValidation(t *testing.T) {
	for _, next := range []string{"https://evil.example/v1/me/albums?limit=50&offset=50", "https://api.spotify.com/v1/me/following?limit=50&offset=50", "https://api.spotify.com/v1/me/albums?limit=50&offset=0"} {
		t.Run(next, func(t *testing.T) {
			testContext := t.Context()
			n := 0
			c, m := setup(t, func(r *http.Request) (*http.Response, error) {
				n++
				return response(200, `{"items":[{"added_at":"2025-01-01T00:00:00Z","album":{"id":"A","name":"N"}}],"next":`+strconvQuote(next)+`}`), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			_, e := c.DiscoverSaved(testContext, "user", "albums")
			if !providerResponseError(e) || n != 1 {
				t.Fatalf("error %v calls %d", e, n)
			}
		})
	}
}
func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }
func TestRefreshAndIsolation(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path == "/v1/me/albums" {
			if r.Header.Get("Authorization") != "Bearer new-access" {
				t.Errorf("refresh bearer: %q", r.Header.Get("Authorization"))
			}
			return response(200, `{"items":[],"next":null}`), nil
		}
		if r.URL.Path == "/v1/me" {
			return response(200, `{"id":"user","account_id":"user"}`), nil
		}
		if r.URL.Path != "/api/token" || r.URL.Host != "accounts.spotify.com" {
			t.Fatal("wrong token endpoint")
		}
		_ = r.ParseForm()
		if r.PostForm.Get("client_secret") != "" || r.PostForm.Get("refresh_token") != "private-refresh" {
			t.Fatal("bad refresh")
		}
		return response(200, `{"access_token":"new-access","token_type":"Bearer","expires_in":3600,"scope":"user-library-read user-follow-read"}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(-time.Minute))
	_, e := c.DiscoverSaved(testContext, "user", "albums")
	if e != nil {
		t.Fatalf("refresh %v", e)
	}
	_, e = c.DiscoverSaved(testContext, "user", "albums")
	if e != nil || calls != 4 {
		t.Fatalf("refresh duplicated: %v, calls %d", e, calls)
	}
	var saved storedGrant
	_ = json.Unmarshal([]byte(m.data[profile("user")]), &saved)
	if saved.RefreshToken != "private-refresh" {
		t.Fatal("refresh lost")
	}
	if _, e = c.DiscoverSaved(testContext, "other", "albums"); !errors.Is(e, libraryauth.ErrOAuthRequired) {
		t.Fatalf("other account %v", e)
	}
	if profile("other") == profile("user") {
		t.Fatal("profile collision")
	}
	c.Close()
	if _, e = c.DiscoverSaved(testContext, "user", "albums"); !errors.Is(e, libraryauth.ErrConfig) {
		t.Fatal("closed", e)
	}
}
func TestInvalidGrantAndAccount(t *testing.T) {
	testContext := t.Context()
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		return response(400, `{"error":"invalid_grant","private":"secret"}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(-time.Minute))
	if _, e := c.DiscoverSaved(testContext, "user", "albums"); !errors.Is(e, libraryauth.ErrOAuthRequired) {
		t.Fatal(e)
	}
	c2, m2 := setup(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, errors.New("unexpected request")
	})
	seed(t, c2, m2, "user", time.Now().Add(time.Hour))
	var g storedGrant
	_ = json.Unmarshal([]byte(m2.data[profile("user")]), &g)
	g.APIAccountID = ""
	b, _ := json.Marshal(g)
	m2.data[profile("user")] = string(b)
	if _, e := c2.DiscoverSaved(testContext, "user", "albums"); !errors.Is(e, libraryauth.ErrAccountMismatch) {
		t.Fatal(e)
	}
	m2.fail = keyring.ErrUnavailable
	if _, e := c2.DiscoverSaved(testContext, "other", "albums"); !errors.Is(e, libraryauth.ErrKeyringUnavailable) {
		t.Fatal(e)
	}
}
func TestExplicitAuthorize(t *testing.T) {
	testContext := t.Context()
	requests := 0
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path == "/api/token" {
			_ = r.ParseForm()
			if r.PostForm.Get("code") != "private-code" || r.PostForm.Get("code_verifier") == "" || r.PostForm.Get("client_secret") != "" {
				t.Error("bad PKCE exchange")
			}
			return response(200, `{"access_token":"private-access","refresh_token":"private-refresh","scope":"user-follow-read user-library-read","token_type":"Bearer","expires_in":3600}`), nil
		}
		if r.URL.Path == "/v1/me" {
			return response(200, `{"id":"user","account_id":"immutable-user"}`), nil
		}
		t.Error("unexpected endpoint")
		return response(500, ""), nil
	})
	if requests != 0 || len(m.data) != 0 {
		t.Fatal("eager IO")
	}
	var authURL string
	e := c.Authorize(testContext, "user", func(s string) {
		authURL = s
		u, err := url.Parse(s)
		if err != nil {
			t.Error(err)
			return
		}
		q := u.Query()
		if u.Host != "accounts.spotify.com" || q.Get("scope") != testScopes || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
			t.Error("invalid authorize URL")
		}
		redirect := q.Get("redirect_uri")
		if !strings.HasPrefix(redirect, "http://127.0.0.1:") {
			t.Error("invalid redirect")
		}
		v := "" // the challenge is checked for its PKCE encoding and length.
		if decoded, err := base64.RawURLEncoding.DecodeString(q.Get("code_challenge")); err != nil || len(decoded) != sha256.Size {
			t.Error("invalid challenge", v)
		}
		callback := func(query string, want int) {
			t.Helper()
			resp, err := http.Get(redirect + "?" + query)
			if err != nil {
				t.Error(err)
				return
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != want || strings.Contains(string(body), "private-code") || strings.Contains(string(body), q.Get("state")) {
				t.Errorf("unsafe callback response: status %d body %q", resp.StatusCode, body)
			}
		}
		state := url.QueryEscape(q.Get("state"))
		callback("state=wrong&code=private-code", 400)
		callback("state="+state+"&state="+state+"&code=private-code", 400)
		callback("state="+state+"&code=private-code&code=other", 400)
		callback("state="+state+"&code=private-code&error=access_denied", 400)
		callback("state="+state+"&code=private-code&bad=%ZZ", 400)
		callback("state="+state+"&code=private-code&extra="+strings.Repeat("x", 1025), 400)
		callback("state="+state+"&code=private-code"+strings.Repeat("&extra=x", 7), 400)
		callback("state="+state+"&code=private-code&extra="+strings.Repeat("x", 2048), 400)
		callback("state="+state+"&code=private-code&scope=user-library-read&iss=spotify&future=bounded", 200)
	})
	if e != nil {
		t.Fatal(e)
	}
	if authURL == "" || requests != 2 || len(m.data) != 1 {
		t.Fatalf("authorize %v requests %d", e, requests)
	}
}

func TestAuthorizationFailureCallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, providerError string
		want                error
	}{
		{"denied", "access_denied", libraryauth.ErrAuthorizationDenied},
		{"other", "unexpected_private_detail", libraryauth.ErrAuthorizationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testContext := t.Context()
			requests := 0
			c, m := setup(t, func(*http.Request) (*http.Response, error) {
				requests++
				return response(200, `{"items":[],"next":null}`), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			stored := m.data[profile("user")]
			if _, err := c.DiscoverSaved(testContext, "user", "albums"); err != nil {
				t.Fatal(err)
			}
			err := c.Authorize(testContext, "user", func(raw string) {
				u, _ := url.Parse(raw)
				redirect := u.Query().Get("redirect_uri")
				state := url.QueryEscape(u.Query().Get("state"))
				for _, query := range []string{
					"state=wrong&error=access_denied",
					"state=" + state + "&error=access_denied&error=other",
					"state=" + state + "&error=" + tc.providerError + "&error_description=private_description",
				} {
					resp, e := http.Get(redirect + "?" + query)
					if e != nil {
						t.Error(e)
						return
					}
					body, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					wantStatus := 400
					if strings.Contains(query, "error_description") {
						wantStatus = 200
					}
					if resp.StatusCode != wantStatus || strings.Contains(string(body), state) || strings.Contains(string(body), "private_description") || strings.Contains(string(body), tc.providerError) {
						t.Errorf("unsafe response: status %d body %q", resp.StatusCode, body)
					}
					if wantStatus == 200 && !strings.Contains(string(body), "Authorization was not granted") {
						t.Errorf("missing denial message: %q", body)
					}
				}
			})
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), tc.providerError) || requests != 1 || m.data[profile("user")] != stored {
				t.Fatalf("failure %v, requests %d, grant preserved %v", err, requests, m.data[profile("user")] == stored)
			}
			if c.Status() != "authorized" {
				t.Fatalf("grant no longer authorized: %s", c.Status())
			}
		})
	}
}
func TestCancellation(t *testing.T) {
	testContext := t.Context()
	c, _ := setup(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("unexpected HTTP")
		return nil, errors.New("unexpected HTTP")
	})
	ctx, cancel := context.WithCancel(testContext)
	var redirect string
	e := c.Authorize(ctx, "user", func(raw string) { u, _ := url.Parse(raw); redirect = u.Query().Get("redirect_uri"); cancel() })
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	client := &http.Client{Timeout: 100 * time.Millisecond}
	if _, e = client.Get(redirect); e == nil {
		t.Fatal("listener still open")
	}
}

func TestConfigurationAndResponseBounds(t *testing.T) {
	testContext := t.Context()
	for _, uri := range []string{"http://localhost/library/oauth/callback", "http://[::1]/library/oauth/callback", "http://0.0.0.0/library/oauth/callback", "https://127.0.0.1/library/oauth/callback", "http://127.0.0.1:0/library/oauth/callback", "http://127.0.0.1/library/oauth/callback?x=1"} {
		if _, e := libraryauth.New(libraryauth.Config{Store: &memory{data: map[string]string{}}, Profile: "p", RedirectURI: uri}); !errors.Is(e, libraryauth.ErrConfig) {
			t.Errorf("accepted redirect %q: %v", uri, e)
		}
	}
	for _, test := range []struct {
		status int
		body   string
		want   int
	}{{403, "private-secret", 403}, {304, "private-secret", 304}, {429, "private-secret", 429}, {200, strings.Repeat("x", 2<<20+1), 0}} {
		c, m := setup(t, func(r *http.Request) (*http.Response, error) {
			v := response(test.status, test.body)
			v.Header.Set("Retry-After", "7")
			return v, nil
		})
		seed(t, c, m, "user", time.Now().Add(time.Hour))
		_, e := c.DiscoverSaved(testContext, "user", "albums")
		if test.want == 0 {
			if !providerResponseError(e) {
				t.Errorf("oversize: %v", e)
			}
			continue
		}
		var he *libraryauth.HTTPError
		if !errors.As(e, &he) || he.Status != test.want || strings.Contains(e.Error(), "private-secret") {
			t.Errorf("HTTP %d: %v", test.status, e)
		}
		if test.want == 429 && he != nil && he.RetryAfter != 7*time.Second {
			t.Errorf("retry %v", he.RetryAfter)
		}
	}
}

func TestImmutableAccountRequired(t *testing.T) {
	testContext := t.Context()
	c, _ := setup(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/token" {
			return response(200, `{"access_token":"access-private","refresh_token":"private-refresh","scope":"user-library-read user-follow-read","token_type":"Bearer","expires_in":3600}`), nil
		}
		return response(200, `{"id":"user"}`), nil
	})
	e := c.Authorize(testContext, "user", func(raw string) {
		u, err := url.Parse(raw)
		if err != nil {
			t.Error(err)
			return
		}
		redirect := u.Query().Get("redirect_uri")
		callback := redirect + "?state=" + url.QueryEscape(u.Query().Get("state")) + "&code=private-code"
		resp, err := http.Get(callback)
		if err != nil {
			t.Error(err)
			return
		}
		resp.Body.Close()
	})
	if !errors.Is(e, libraryauth.ErrAccountMismatch) {
		t.Fatalf("missing account_id: %v", e)
	}
}

func TestDiscoverArtistAlbums(t *testing.T) {
	testContext := t.Context()
	var paths []string
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.String())
		if r.Header.Get("Authorization") != "Bearer private-access" || r.URL.Host != "api.spotify.com" || r.URL.Path != "/v1/artists/"+testArtistID+"/albums" || r.URL.Query().Get("include_groups") != testArtistAlbumGroups {
			t.Errorf("unexpected request %s", r.URL)
		}
		q := r.URL.Query()
		if q.Get("limit") != "10" || len(q) != 3 {
			t.Errorf("unexpected paging request %s", r.URL)
		}
		if q.Get("offset") == "0" {
			items := []map[string]any{{"id": "A", "name": "Album", "artists": []map[string]string{{"id": testArtistID, "name": "First"}, {"id": "Y", "name": "Second"}}}, {"id": "B", "name": "Single", "artists": []map[string]string{{"id": testArtistID}}}, {"id": "C", "name": "Compilation", "artists": []map[string]string{{"id": testArtistID}}}}
			for i := 3; i < 10; i++ {
				items = append(items, map[string]any{"id": strconv.Itoa(i), "name": "Extra", "artists": []map[string]string{{"id": testArtistID}}})
			}
			next := "https://api.spotify.com/v1/artists/" + testArtistID + "/albums?include_groups=" + testArtistAlbumGroups + "&limit=10&offset=10"
			body, _ := json.Marshal(map[string]any{"items": items, "next": next, "offset": 0, "limit": 10, "total": 12})
			return response(200, string(body)), nil
		}
		if q.Get("offset") != "10" {
			t.Errorf("unexpected offset %s", r.URL)
		}
		return response(200, `{"items":[{"id":"A","name":"Duplicate"},{"id":"D","name":"Appearance","album_group":"appears_on","artists":[{"id":"`+testArtistID+`","name":"Guest"}]}],"next":null,"offset":10,"limit":10,"total":12}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	items, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
	if err != nil || len(items) != 10 || len(paths) != 2 {
		t.Fatalf("items %#v, error %v, paths %v", items, err, paths)
	}
	if items[0].ID != "spotify:album:A" || items[0].Name != "Album" || items[0].Artist != "First, Second" || strings.Join(items[0].ArtistIDs, ",") != testArtistURI+",spotify:artist:Y" || items[1].Name != "Single" || items[2].Name != "Compilation" || items[9].Name != "Extra" {
		t.Fatalf("bad discography %#v", items)
	}
	for _, item := range items {
		if !item.AddedAt.IsZero() {
			t.Fatalf("album treated as saved: %#v", item)
		}
	}
}

func TestDiscoverArtistAlbumsFiltersForeignFeatureAndKeepsAlbumCredits(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("include_groups") != testArtistAlbumGroups || r.URL.Query().Get("limit") != "10" || r.URL.Query().Get("offset") != strconv.Itoa((calls-1)*10) {
			t.Errorf("unexpected artist query: %s", r.URL)
		}
		if calls == 1 {
			next := "https://api.spotify.com" + r.URL.Path + "?offset=10"
			return response(200, `{"items":[{"id":"wayne","name":"Lil Wayne album","artists":[{"id":"wayne"}],"tracks":{"items":[{"artists":[{"id":"`+testArtistID+`"}]}]}},{"id":"own","name":"Kendrick album","artists":[{"id":"`+testArtistID+`"}]},{"id":"collab","name":"Co-credit","artists":[{"id":"other"},{"id":"`+testArtistID+`"}]},{"id":"guest","name":"Appearance","album_group":"appears_on","artists":[{"id":"`+testArtistID+`"}]},{"id":"unknown","name":"Unknown"}],"next":`+strconvQuote(next)+`}`), nil
		}
		return response(200, `{"items":[{"id":"own","name":"Duplicate","artists":[{"id":"`+testArtistID+`"}]},{"id":"later","name":"Next album","artists":[{"id":"`+testArtistID+`"}]}],"next":null}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	items, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
	if err != nil || calls != 2 || len(items) != 3 || items[0].ID != "spotify:album:own" || items[1].ID != "spotify:album:collab" || items[2].ID != "spotify:album:later" {
		t.Fatalf("items %#v err %v calls %d", items, err, calls)
	}
}

func TestDiscoverArtistAlbumsRejectsNext(t *testing.T) {
	base := "https://api.spotify.com/v1/artists/" + testArtistID + "/albums?include_groups=" + testArtistAlbumGroups + "&limit=10&offset=10"
	for _, next := range []string{
		strings.Replace(base, testArtistID, "ABCDEFGHIJ0123456789ab", 1),
		strings.Replace(base, "api.spotify.com", "evil.example", 1),
		strings.Replace(base, "https:", "http:", 1),
		strings.Replace(base, "https://", "https://attacker@", 1),
		base + "#fragment",
		strings.Replace(base, "include_groups="+testArtistAlbumGroups, "include_groups=album", 1),
		strings.Replace(base, testArtistAlbumGroups, testArtistAlbumGroups+",appears_on", 1),
		strings.Replace(base, "limit=10", "limit=11", 1),
		strings.Replace(base, "offset=10", "offset=0", 1),
		strings.Replace(base, "offset=10", "offset=20", 1),
		base + "&offset=20",
		base + "&limit=10",
	} {
		t.Run(next, func(t *testing.T) {
			testContext := t.Context()
			calls := 0
			c, m := setup(t, func(*http.Request) (*http.Response, error) {
				calls++
				return response(200, `{"items":[{"id":"A","name":"Album"}],"offset":0,"limit":10,"total":20,"next":`+strconvQuote(next)+`}`), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			_, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
			if !providerResponseError(err) || !strings.Contains(err.Error(), "artist albums page 1 pagination") || strings.Contains(err.Error(), next) || calls != 1 {
				t.Fatalf("error %v calls %d", err, calls)
			}
		})
	}
}

func TestDiscoverArtistAlbumsRejectsBodyPaging(t *testing.T) {
	for _, body := range []string{
		`{"items":[{"id":"A","name":"Album"}],"offset":0,"limit":11,"total":1,"next":null}`,
		`{"items":[{"id":"A","name":"Album"}],"offset":0,"limit":-1,"total":1,"next":null}`,
		`{"items":[{"id":"A","name":"Album"}],"offset":2,"limit":10,"total":1,"next":null}`,
	} {
		t.Run(body, func(t *testing.T) {
			testContext := t.Context()
			c, m := setup(t, func(*http.Request) (*http.Response, error) { return response(200, body), nil })
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			if _, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI); !providerResponseError(err) {
				t.Fatal(err)
			}
		})
	}
	t.Run("later offset mismatch", func(t *testing.T) {
		testContext := t.Context()
		calls := 0
		c, m := setup(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				next := "https://api.spotify.com" + r.URL.Path + "?include_groups=" + testArtistAlbumGroups + "&limit=10&offset=10"
				return response(200, `{"items":[{"id":"A","name":"Album"}],"offset":0,"limit":10,"total":20,"next":`+strconvQuote(next)+`}`), nil
			}
			return response(200, `{"items":[{"id":"B","name":"Album"}],"offset":11,"limit":10,"total":20,"next":null}`), nil
		})
		seed(t, c, m, "user", time.Now().Add(time.Hour))
		if _, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI); !providerResponseError(err) || calls != 2 {
			t.Fatalf("error %v calls %d", err, calls)
		}
	})
}

func TestDiscoverArtistAlbumsBounds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		unique bool
		pages  int
		reject bool
	}{
		{"50 pages", false, 50, false},
		{"100 pages, 1000 unique", true, 100, false},
		{"101 pages with duplicates", false, 100, true},
		{"over 1000 uniques", true, 100, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				testContext := t.Context()
				calls := 0
				c, m := setup(t, func(r *http.Request) (*http.Response, error) {
					calls++
					if got := r.URL.Query().Get("offset"); got != strconv.Itoa((calls-1)*10) {
						t.Errorf("offset %s on call %d", got, calls)
					}
					items := make([]map[string]any, 10)
					for i := range items {
						id := "A"
						if tc.unique {
							id = strconv.Itoa((calls-1)*10 + i)
						}
						items[i] = map[string]any{"id": id, "name": "Album", "artists": []map[string]string{{"id": testArtistID}}}
					}
					var next any
					if tc.reject || calls < tc.pages {
						next = "https://api.spotify.com" + r.URL.Path + "?include_groups=" + testArtistAlbumGroups + "&limit=10&offset=" + strconv.Itoa(calls*10)
					}
					body, _ := json.Marshal(map[string]any{"items": items, "next": next, "offset": (calls - 1) * 10, "limit": 10, "total": tc.pages * 10})
					return response(200, string(body)), nil
				})
				seed(t, c, m, "user", time.Now().Add(time.Hour))
				items, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
				if calls != tc.pages || (tc.reject && !providerResponseError(err)) || (!tc.reject && (err != nil || len(items) != map[bool]int{true: tc.pages * 10, false: 1}[tc.unique])) {
					t.Fatalf("items %d error %v calls %d", len(items), err, calls)
				}
			})
		})
	}
}

func TestDiscoverArtistAlbumsAuthorizationAndStatus(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c, m := setup(t, func(*http.Request) (*http.Response, error) {
		calls++
		return response(403, "private body"), nil
	})
	for _, uri := range []string{"", "spotify:artist:short", testArtistURI + "/albums", "spotify:artist:0123456789abcdefghijK!"} {
		if _, err := c.DiscoverArtistAlbums(testContext, "user", uri); !errors.Is(err, libraryauth.ErrConfig) {
			t.Fatalf("invalid URI %q: %v", uri, err)
		}
	}
	if _, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI); !errors.Is(err, libraryauth.ErrOAuthRequired) {
		t.Fatal(err)
	}
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	var g storedGrant
	_ = json.Unmarshal([]byte(m.data[profile("user")]), &g)
	g.APIAccountID = ""
	b, _ := json.Marshal(g)
	m.data[profile("user")] = string(b)
	if _, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI); !errors.Is(err, libraryauth.ErrAccountMismatch) {
		t.Fatal(err)
	}
	seed(t, c, m, "other", time.Now().Add(time.Hour))
	_, err := c.DiscoverArtistAlbums(testContext, "other", testArtistURI)
	var httpErr *libraryauth.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 403 || strings.Contains(err.Error(), "private body") || calls != 1 {
		t.Fatalf("status %v calls %d", err, calls)
	}
}

func TestDiscoverSavedDoesNotFetchArtistAlbums(t *testing.T) {
	testContext := t.Context()
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/v1/artists/") {
			t.Fatal("saved library queried artist albums")
		}
		if r.URL.Path == "/v1/me/albums" {
			return response(200, `{"items":[],"next":null}`), nil
		}
		if r.URL.Path == "/v1/me/following" {
			return response(200, `{"artists":{"items":[],"next":null}}`), nil
		}
		t.Fatalf("unexpected request %s", r.URL)
		return nil, errors.New("unexpected request")
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	for _, kind := range []string{"albums", "artists"} {
		if _, err := c.DiscoverSaved(testContext, "user", kind); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFollowedArtistsNextAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, next string
	}{
		{"omitted limit", "https://api.spotify.com/v1/me/following?after=X&type=artist"},
		{"changed limit", "https://api.spotify.com/v1/me/following?limit=20&type=artist&after=X"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testContext := t.Context()
			calls := 0
			c, m := setup(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return response(200, `{"artists":{"items":[{"id":"A","name":"First"}],"cursors":{"after":"different"},"next":`+strconvQuote(tc.next)+`}}`), nil
				}
				if r.URL.String() != tc.next {
					t.Errorf("provider next was not used")
				}
				return response(200, `{"artists":{"items":[{"id":"A","name":"Duplicate"},{"id":"B","name":"Second"}],"next":null}}`), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			items, err := c.DiscoverSaved(testContext, "user", "artists")
			if err != nil || calls != 2 || len(items) != 2 || items[0].ID != "spotify:artist:A" || items[0].Name != "First" || items[1].ID != "spotify:artist:B" {
				t.Fatalf("items %#v error %v calls %d", items, err, calls)
			}
		})
	}
}

func TestFollowedArtistsRejectsNext(t *testing.T) {
	base := "https://api.spotify.com/v1/me/following?type=artist&after=X"
	for _, next := range []string{
		base + "&type=artist", base + "&after=Y", base + "&limit=20&limit=50",
		base + "&limit=0", base + "&limit=51", base + "&limit=abc", base + "&offset=0",
		"https://api.spotify.com/v1/me/following?type=album&after=X",
		"https://api.spotify.com/v1/me/following?type=artist",
		"https://api.spotify.com/v1/me/following?type=artist&after=",
		base + strings.Repeat("z", 256), base + "#fragment",
		base + "%ZZ",
		strings.Replace(base, "api.spotify.com", "evil.example", 1),
		strings.Replace(base, "https:", "http:", 1),
		strings.Replace(base, "https://", "https://attacker@", 1),
		strings.Replace(base, "/v1/me/following", "/v1/me/albums", 1),
		strings.Replace(base, "/v1/me/following", "/v1/me/%66ollowing", 1),
	} {
		t.Run(next, func(t *testing.T) {
			testContext := t.Context()
			calls := 0
			c, m := setup(t, func(*http.Request) (*http.Response, error) {
				calls++
				return response(200, `{"artists":{"items":[{"id":"A","name":"First"}],"next":`+strconvQuote(next)+`}}`), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			items, err := c.DiscoverSaved(testContext, "user", "artists")
			if items != nil || !providerResponseError(err) || !strings.Contains(err.Error(), "followed artists pagination") || strings.Contains(err.Error(), next) || calls != 1 {
				t.Fatalf("items %#v error %v calls %d", items, err, calls)
			}
		})
	}
}

func TestFollowedArtistsCursorCycle(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c, m := setup(t, func(*http.Request) (*http.Response, error) {
		calls++
		next := "https://api.spotify.com/v1/me/following?type=artist&after=X&limit=20"
		if calls == 2 {
			next = "https://api.spotify.com/v1/me/following?limit=50&after=X&type=artist"
		}
		return response(200, `{"artists":{"items":[{"id":"A","name":"First"}],"next":`+strconvQuote(next)+`}}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	items, err := c.DiscoverSaved(testContext, "user", "artists")
	if items != nil || !providerResponseError(err) || !strings.Contains(err.Error(), "followed artists pagination") || calls != 2 {
		t.Fatalf("items %#v error %v calls %d", items, err, calls)
	}
}

func TestFollowedArtistsRequiredResponse(t *testing.T) {
	for _, tc := range []struct {
		body, stage string
	}{
		{`{}`, "pagination"}, {`{"artists":null}`, "pagination"},
		{`{"artists":{}}`, "pagination"}, {`{"artists":{"items":null}}`, "pagination"},
		{`{"artists":{"items":[{"id":"A","name":"First"},{"id":"B"}]}}`, "item"},
		{`{"artists":{"items":[{"name":"No ID"}]}}`, "item"},
		{`{"artists":{"items":[],"next":null}}`, ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			testContext := t.Context()
			c, m := setup(t, func(*http.Request) (*http.Response, error) { return response(200, tc.body), nil })
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			items, err := c.DiscoverSaved(testContext, "user", "artists")
			if tc.stage == "" {
				if err != nil || items == nil || len(items) != 0 {
					t.Fatalf("empty items %#v error %v", items, err)
				}
			} else if items != nil || !providerResponseError(err) || !strings.Contains(err.Error(), "followed artists "+tc.stage) || strings.Contains(err.Error(), "private-access") {
				t.Fatalf("items %#v error %v", items, err)
			}
		})
	}
}

func TestFollowedArtistsLaterPageFailureIsNotEmpty(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c, m := setup(t, func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return response(200, `{"artists":{"items":[{"id":"A","name":"First"}],"next":"https://api.spotify.com/v1/me/following?type=artist&after=A"}}`), nil
		}
		return response(200, `{"artists":{}}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	items, err := c.DiscoverSaved(testContext, "user", "artists")
	if items != nil || !providerResponseError(err) || !strings.Contains(err.Error(), "followed artists pagination") || calls != 2 {
		t.Fatalf("items %#v error %v calls %d", items, err, calls)
	}
}

func TestArtistAlbumsTakedownAndPartialCredits(t *testing.T) {
	testContext := t.Context()
	c, m := setup(t, func(*http.Request) (*http.Response, error) {
		return response(200, `{"items":[{"id":"A","name":"First","artists":[{"id":"`+testArtistID+`"},{"name":"Guest"},{}]},{"id":"T","name":""},null,{"id":"B","name":"Second","artists":[]},{"id":"A","name":"Duplicate"}],"next":null,"offset":0,"limit":10}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	items, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
	if err != nil || len(items) != 1 || items[0].ID != "spotify:album:A" || items[0].Artist != "Guest" || strings.Join(items[0].ArtistIDs, ",") != testArtistURI {
		t.Fatalf("items %#v error %v", items, err)
	}
}

func TestArtistAlbumsRequiredItemsAndStages(t *testing.T) {
	for _, tc := range []struct{ body, stage string }{
		{`{"items":[],"next":null}`, ""},
		{`{}`, "items"}, {`{"items":null}`, "items"},
		{`{"items":[{"name":"Known"}]}`, "identity"},
		{`{"items":`, "decode"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			testContext := t.Context()
			c, m := setup(t, func(*http.Request) (*http.Response, error) { return response(200, tc.body), nil })
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			items, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
			if tc.stage == "" {
				if err != nil || items == nil || len(items) != 0 {
					t.Fatalf("items %#v error %v", items, err)
				}
			} else if items != nil || !providerResponseError(err) || !strings.Contains(err.Error(), "artist albums page 1 "+tc.stage) || strings.Contains(err.Error(), "private-access") {
				t.Fatalf("items %#v error %v", items, err)
			}
		})
	}
}

func TestArtistAlbumsNextOptionalDefaults(t *testing.T) {
	for _, query := range []string{
		"include_groups=compilation,single,album&limit=10&offset=10",
		"offset=10", "offset=10&market=ES",
	} {
		t.Run(query, func(t *testing.T) {
			testContext := t.Context()
			calls := 0
			c, m := setup(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return response(200, `{"items":[{"id":"A","name":"First","artists":[{"id":"`+testArtistID+`"}]}],"offset":0,"limit":10,"next":`+strconvQuote("https://api.spotify.com"+r.URL.Path+"?"+query)+`}`), nil
				}
				if r.URL.Query().Get("include_groups") != testArtistAlbumGroups || r.URL.Query().Get("limit") != "10" {
					t.Errorf("unexpected paging query in %s", r.URL)
				}
				return response(200, `{"items":[{"id":"B","name":"Second","artists":[{"id":"`+testArtistID+`"}]}],"next":null}`), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			items, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
			if err != nil || len(items) != 2 || calls != 2 {
				t.Fatalf("items %#v error %v calls %d", items, err, calls)
			}
		})
	}
}

func TestArtistAlbumsLaterPageSchema(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return response(200, `{"items":[{"id":"A","name":"First"}],"next":`+strconvQuote("https://api.spotify.com"+r.URL.Path+"?offset=10")+`}`), nil
		}
		return response(200, `{"items":null}`), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	items, err := c.DiscoverArtistAlbums(testContext, "user", testArtistURI)
	if items != nil || !providerResponseError(err) || !strings.Contains(err.Error(), "artist albums page 2 items") || calls != 2 {
		t.Fatalf("items %#v error %v calls %d", items, err, calls)
	}
}
