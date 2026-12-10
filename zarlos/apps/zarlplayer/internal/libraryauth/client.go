// Package libraryauth provides a separate, read-only Spotify Web API grant for
// saved-library membership. It never starts a browser or borrows playback credentials.
package libraryauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	oauthClientIDParam = "client_id"
	spotifyScheme      = "https"
	artistKind         = "artists"
	spotifyAPIHost     = "api.spotify.com"
	savedAlbumsKind    = "albums"
	DefaultClientID    = "6c09532250a04dbb9abeef3470fc631d"
	DefaultRedirectURI = "http://127.0.0.1:8989/library/oauth/callback"
	callbackPath       = "/library/oauth/callback"
	scopes             = "user-library-read user-follow-read"
)

var (
	ErrOAuthRequired = music.ErrLibraryAuthorizationRequired
	// ErrAuthorizationRequired is an alias for the missing-grant condition.
	ErrAuthorizationRequired = ErrOAuthRequired
	ErrConfig                = music.ErrLibraryAuthorizationConfig
	ErrAccountMismatch       = music.ErrLibraryAccountMismatch
	ErrKeyringUnavailable    = music.ErrLibraryKeyringUnavailable
	ErrAuthorizationDenied   = music.ErrLibraryAuthorizationDenied
	ErrAuthorizationFailed   = music.ErrLibraryAuthorizationFailed
	errResponse              = errors.New("invalid provider response")
)

type HTTPError = music.ProviderHTTPError

type Access = music.LibraryProvider

// Config is independent of playback and requires a Secret Service-compatible backend.
type Config struct {
	ClientID, RedirectURI, Profile string
	Store                          keyring.Backend
	HTTPClient                     *http.Client
}
type grant struct {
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
type Client struct {
	cfg       Config
	mu        sync.Mutex
	grants    map[string]grant
	closed    bool
	gate      *requestGate
	stopGate  func()        // Owns cancellation returned by newRequestGate; Close invokes it once.
	tokenGate chan struct{} // Serializes lookup, refresh, and grant persistence.
}

var _ Access = (*Client)(nil)

// New validates a loopback registration without performing I/O. A registered
// no-port loopback URI permits the OS-selected port prescribed for native apps.
func New(cfg Config) (*Client, error) {
	if cfg.ClientID == "" {
		cfg.ClientID = DefaultClientID
	}
	if cfg.RedirectURI == "" {
		cfg.RedirectURI = DefaultRedirectURI
	}
	if cfg.Store == nil || cfg.Profile == "" || !validClientID(cfg.ClientID) || !validRedirect(cfg.RedirectURI) {
		return nil, ErrConfig
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	gate, stopGate := newRequestGate()
	c := &Client{cfg: cfg, grants: make(map[string]grant), gate: gate, stopGate: stopGate, tokenGate: make(chan struct{}, 1)}
	c.tokenGate <- struct{}{}
	return c, nil
}
func validRedirect(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "http" || u.Path != callbackPath || u.RawQuery != "" || u.Fragment != "" || u.User != nil || u.Opaque != "" || u.EscapedPath() != callbackPath {
		return false
	}
	if u.Hostname() != "127.0.0.1" {
		return false
	}
	if u.Port() != "" {
		n, e := strconv.Atoi(u.Port())
		if e != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}
func validClientID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, ch := range id {
		if !strings.ContainsRune("0123456789abcdef", ch) {
			return false
		}
	}
	return true
}

// Configured reports validated configuration, without touching the keyring/network.
func (c *Client) Configured() bool {
	return c != nil && c.cfg.Store != nil && validRedirect(c.cfg.RedirectURI) && c.cfg.Profile != "" && validClientID(c.cfg.ClientID)
}
func (c *Client) Status() string {
	if c == nil {
		return "unavailable"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return "closed"
	}
	if len(c.grants) > 0 {
		return "authorized"
	}
	return "authorization required"
}
func (c *Client) Close() error {
	c.stopGate() // Cancel token and HTTP waiters before acquiring the memory mutex.
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	clear(c.grants)
	return nil
}
func (c *Client) profile(account string) string {
	sum := sha256.Sum256([]byte(account))
	return filepath.Join(c.cfg.Profile, "library-oauth", c.cfg.ClientID, hex.EncodeToString(sum[:]))
}
func hasScopes(s string) bool {
	a, b := false, false
	for _, v := range strings.Fields(s) {
		if v == "user-library-read" {
			a = true
		}
		if v == "user-follow-read" {
			b = true
		}
	}
	return a && b
}
func (c *Client) valid(g grant, account string) error {
	if g.Version != 1 || g.ClientID != c.cfg.ClientID || g.NativeAccount != account || g.APIAccountID == "" || g.UserID != account {
		return ErrAccountMismatch
	}
	if !hasScopes(g.Scope) || g.AccessToken == "" || g.RefreshToken == "" || g.ExpiresAt.IsZero() {
		return ErrOAuthRequired
	}
	return nil
}
func (c *Client) save(ctx context.Context, account string, g grant) error {
	b, e := json.Marshal(g) //nolint:gosec // OAuth grant serialization intentionally includes access_token for keyring persistence.
	if e != nil {
		return errResponse
	}
	if e = c.cfg.Store.Store(ctx, c.profile(account), string(b)); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrKeyringUnavailable
	}
	return nil
}

// admitToken serializes all grant-changing work, but never blocks cancellation.
// The returned context links keyring calls to Close as well as the caller.
func (c *Client) admitToken(ctx context.Context) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	select {
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-c.gate.ctx.Done():
		return nil, nil, context.Canceled
	case <-c.tokenGate:
	}
	if err := ctx.Err(); err != nil {
		c.tokenGate <- struct{}{}
		return nil, nil, err
	}
	if c.gate.ctx.Err() != nil {
		c.tokenGate <- struct{}{}
		return nil, nil, context.Canceled
	}
	work, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.gate.ctx, cancel)
	return work, func() { stop(); cancel(); c.tokenGate <- struct{}{} }, nil
}

// token serializes lookup and refresh across calls for this client. No refresh is
// attempted on API 401/403; explicit authorization is required instead.
func (c *Client) token(ctx context.Context, account string) (string, error) {
	if account == "" {
		return "", ErrAccountMismatch
	}
	work, release, err := c.admitToken(ctx)
	if err != nil {
		if c.gate.ctx.Err() != nil && ctx.Err() == nil {
			return "", ErrConfig
		}
		return "", err
	}
	defer release()
	c.mu.Lock()
	closed := c.closed
	g, ok := c.grants[account]
	c.mu.Unlock()
	if closed {
		return "", ErrConfig
	}
	if err := work.Err(); err != nil {
		return "", err
	}
	if !ok {
		raw, e := c.cfg.Store.Lookup(work, c.profile(account))
		if c.gate.ctx.Err() != nil {
			return "", context.Canceled
		}
		if e != nil {
			if work.Err() != nil {
				return "", work.Err()
			}
			if errors.Is(e, keyring.ErrNotFound) {
				return "", ErrOAuthRequired
			}
			return "", ErrKeyringUnavailable
		}
		if json.Unmarshal([]byte(raw), &g) != nil {
			return "", ErrOAuthRequired
		}
		if e = c.valid(g, account); e != nil {
			return "", e
		}
		if err := work.Err(); err != nil {
			return "", err
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return "", ErrConfig
		}
		c.grants[account] = g
		c.mu.Unlock()
	}
	if time.Until(g.ExpiresAt) > 30*time.Second {
		return g.AccessToken, nil
	}
	v := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.RefreshToken}, oauthClientIDParam: {c.cfg.ClientID}}
	r, e := c.postToken(work, v)
	if e != nil {
		return "", e
	}
	if r.RefreshToken == "" {
		r.RefreshToken = g.RefreshToken
	}
	if r.Scope == "" {
		r.Scope = g.Scope
	}
	identity, userID, e := c.identity(work, r.AccessToken)
	if e != nil {
		return "", e
	}
	if identity != g.APIAccountID || userID != account {
		return "", ErrAccountMismatch
	}
	updated := g
	updated.AccessToken = r.AccessToken
	updated.RefreshToken = r.RefreshToken
	updated.Scope = r.Scope
	updated.ExpiresAt = time.Now().Add(time.Duration(r.ExpiresIn) * time.Second)
	if e = c.valid(updated, account); e != nil {
		return "", e
	}
	if e = c.save(work, account, updated); e != nil {
		return "", e
	}
	if err := work.Err(); err != nil {
		return "", err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return "", ErrConfig
	}
	c.grants[account] = updated
	c.mu.Unlock()
	return updated.AccessToken, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
}

func (c *Client) postToken(ctx context.Context, v url.Values) (tokenResponse, error) {
	var t tokenResponse
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://accounts.spotify.com/api/token", strings.NewReader(v.Encode()))
	if e != nil {
		return t, errResponse
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, e := c.do(req)
	if e != nil {
		if ctx.Err() != nil {
			return t, ctx.Err()
		}
		var status *HTTPError
		if errors.As(e, &status) {
			return t, status
		}
		if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return t, e
		}
		return t, errResponse
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusBadRequest {
			var failure struct {
				Error string `json:"error"`
			}
			_ = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&failure)
			if failure.Error == "invalid_grant" {
				return t, ErrOAuthRequired
			}
		}
		h := responseStatus(resp)
		h.Operation = "library token"
		return t, h
	}
	if e = decodeBounded(resp.Body, &t); e != nil || t.AccessToken == "" || !strings.EqualFold(t.TokenType, "Bearer") || t.ExpiresIn <= 0 || t.ExpiresIn > 86400 {
		return tokenResponse{}, errResponse
	}
	return t, nil
}
func httpStatus(r *http.Response) *HTTPError {
	h := &HTTPError{Status: r.StatusCode}
	if r.StatusCode != http.StatusTooManyRequests {
		return h
	}
	v := strings.TrimSpace(r.Header.Get("Retry-After"))
	now := time.Now()
	// UnixNano consumers cannot represent a later deadline. Saturate only at
	// that boundary, not at an arbitrary short retry interval such as 24 hours.
	latest := time.Unix(0, int64(^uint64(0)>>1))
	maxWait := latest.Sub(now)
	if v != "" {
		digits := true
		for _, ch := range v {
			if ch < '0' || ch > '9' {
				digits = false
				break
			}
		}
		if digits {
			h.RetryAfterPresent = true
			// Leading zeroes do not make a small delta an overflow.
			numeric := strings.TrimLeft(v, "0")
			if numeric == "" {
				numeric = "0"
			}
			seconds, err := strconv.ParseInt(numeric, 10, 64)
			if err != nil || maxWait <= 0 || time.Duration(seconds) > maxWait/time.Second {
				h.RetryAt, h.RetryAfter = latest, maxWait
			} else {
				h.RetryAfter = time.Duration(seconds) * time.Second
				h.RetryAt = now.Add(h.RetryAfter)
			}
		} else if date, err := http.ParseTime(v); err == nil {
			h.RetryAfterPresent = true
			h.RetryAt = date
			if date.After(latest) {
				h.RetryAt, h.RetryAfter = latest, maxWait
			} else if date.After(now) {
				h.RetryAfter = date.Sub(now)
			}
		}
	}
	return h
}

// operationForPath never reflects an untrusted URL, query, ID, or token.
func operationForPath(path string) string {
	switch path {
	case "/v1/me/albums":
		return "saved albums"
	case "/v1/me/following":
		return "followed artists"
	case catalogPath:
		return "catalog search"
	case "/v1/me":
		return "account profile"
	}
	const prefix = "/v1/artists/"
	if strings.HasPrefix(path, prefix) {
		rest := strings.TrimPrefix(path, prefix)
		if id, ok := strings.CutSuffix(rest, "/albums"); ok && id != "" && !strings.Contains(id, "/") {
			return "artist albums"
		}
	}
	return ""
}

// Never forward the bearer token or authorization code to a redirect target.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	operation := operationForPath(req.URL.Path)
	if req.URL.Path == "/api/token" {
		operation = "library token"
	}
	if err := c.gate.acquire(req.Context(), operation); err != nil {
		return nil, err
	}
	// The client's shutdown also cancels requests already inside the transport.
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(c.gate.ctx, cancel)
	release := func() { stop(); cancel(); c.gate.complete() }
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	client := *c.cfg.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req.Clone(ctx))
	if err != nil {
		release()
		return nil, err
	}
	status := c.gate.observe(resp) // Parse response metadata once before releasing the request.
	resp.Body = &gateBody{ReadCloser: resp.Body, release: release, status: status}
	return resp, nil
}
func (c *Client) get(ctx context.Context, raw, token string, dst any) error {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(reqCtx, http.MethodGet, raw, nil)
	if e != nil {
		return errResponse
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, e := c.do(req)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var status *HTTPError
		if errors.As(e, &status) {
			return status
		}
		if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return e
		}
		return errResponse
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h := responseStatus(resp)
		h.Operation = operationForPath(req.URL.Path)
		return h
	}
	return decodeBounded(resp.Body, dst)
}
func decodeBounded(body io.Reader, dst any) error {
	b, e := io.ReadAll(io.LimitReader(body, (2<<20)+1))
	if e != nil || len(b) > 2<<20 {
		return errResponse
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	if dec.Decode(dst) != nil {
		return errResponse
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return errResponse
	}
	return nil
}
func (c *Client) identity(ctx context.Context, access string) (string, string, error) {
	var m struct {
		ID        string `json:"id"`
		AccountID string `json:"account_id"`
	}
	if e := c.get(ctx, "https://api.spotify.com/v1/me", access, &m); e != nil {
		return "", "", e
	}
	if m.AccountID == "" || m.ID == "" {
		return "", "", ErrAccountMismatch
	}
	return m.AccountID, m.ID, nil
}

func validNext(raw, path string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == spotifyScheme && u.Host == spotifyAPIHost && u.User == nil && u.Path == path && u.Fragment == "" && u.RawQuery != ""
}

// artistNextCursor validates a provider-supplied following link before it is fetched.
func artistNextCursor(raw string) (string, bool) {
	const path = "/v1/me/following"
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != spotifyScheme || u.Host != spotifyAPIHost || u.User != nil || u.Opaque != "" || u.Path != path || u.EscapedPath() != path || strings.Contains(raw, "#") {
		return "", false
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(q) < 2 || len(q) > 3 || len(q["type"]) != 1 || q.Get("type") != "artist" || len(q["after"]) != 1 || q.Get("after") == "" || len(q.Get("after")) > 256 || len(q["limit"]) > 1 {
		return "", false
	}
	if len(q) == 3 {
		if len(q["limit"]) != 1 {
			return "", false
		}
		limit, e := strconv.Atoi(q.Get("limit"))
		if e != nil || limit < 1 || limit > 50 {
			return "", false
		}
	}
	return q.Get("after"), true
}

type providerImage struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func imageURL(images []providerImage) string {
	var best string
	var bestArea int64
	for _, image := range images {
		raw := image.URL
		if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "\r\n\t") {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Port() != "" || u.Path == "" || u.Fragment != "" {
			continue
		}
		host := strings.ToLower(u.Hostname())
		allowed := false
		for _, domain := range []string{"i.scdn.co", "mosaic.scdn.co", "spotifycdn.com"} {
			if host == domain || strings.HasSuffix(host, "."+domain) {
				allowed = true
				break
			}
		}
		if !allowed {
			continue
		}
		w, h := image.Width, image.Height
		if w < 0 || h < 0 || (w == 0) != (h == 0) || w > 2048 || h > 2048 {
			continue
		}
		area := int64(w) * int64(h)
		if area > 4_000_000 {
			continue
		}
		if best == "" || area > bestArea {
			best, bestArea = raw, area
		}
	}
	return best
}

type followedArtist struct {
	ID, Name string
	Images   []providerImage `json:"images"`
}
type followedArtistsPage struct {
	Items *[]followedArtist `json:"items"`
	Next  *string           `json:"next"`
}

// DiscoverSaved returns membership only. Kinds are "albums" and "artists";
// rows contain canonical Spotify URIs and never infer membership from playlists.
func (c *Client) DiscoverSaved(ctx context.Context, account, kind string) ([]music.SavedItem, error) {
	if kind != savedAlbumsKind && kind != artistKind {
		return nil, ErrConfig
	}
	token, e := c.token(ctx, account)
	if e != nil {
		return nil, e
	}
	path := "/v1/me/albums"
	raw := "https://api.spotify.com/v1/me/albums?limit=50&offset=0"
	if kind == artistKind {
		path = "/v1/me/following"
		raw = "https://api.spotify.com/v1/me/following?type=artist&limit=50"
	}
	out := []music.SavedItem{}
	seen := map[string]bool{}
	visited := map[string]bool{}
	seenAfter := map[string]bool{}
	artistItemError := fmt.Errorf("%w: followed artists item", errResponse)
	artistPageError := fmt.Errorf("%w: followed artists pagination", errResponse)
	count := 0
	for page := range 40 {
		if visited[raw] || !validNext(raw, path) {
			if kind == artistKind {
				return nil, artistPageError
			}
			return nil, errResponse
		}
		visited[raw] = true
		var body struct {
			Items []struct {
				AddedAt string `json:"added_at"`
				Album   struct {
					ID, Name string
					Artists  []struct{ ID, Name string }
					Images   []providerImage `json:"images"`
				} `json:"album"`
			} `json:"items"`
			Next    *string              `json:"next"`
			Artists *followedArtistsPage `json:"artists"`
		}
		if e = c.get(ctx, raw, token, &body); e != nil {
			if kind == artistKind && errors.Is(e, errResponse) {
				return nil, artistPageError
			}
			return nil, e
		}
		n := len(body.Items)
		if kind == artistKind {
			if body.Artists == nil || body.Artists.Items == nil {
				return nil, artistPageError
			}
			n = len(*body.Artists.Items)
		}
		count += n
		if n > 50 || count > 1000 {
			if kind == artistKind {
				return nil, artistPageError
			}
			return nil, errResponse
		}
		if kind == savedAlbumsKind {
			for _, v := range body.Items {
				if v.Album.ID == "" || v.Album.Name == "" || v.AddedAt == "" {
					return nil, errResponse
				}
				at, e := time.Parse(time.RFC3339Nano, v.AddedAt)
				if e != nil {
					return nil, errResponse
				}
				id := "spotify:album:" + v.Album.ID
				if seen[id] {
					continue
				}
				seen[id] = true
				item := music.SavedItem{ID: id, Name: v.Album.Name, AddedAt: at, ImageURL: imageURL(v.Album.Images)}
				for _, a := range v.Album.Artists {
					if a.ID == "" {
						return nil, errResponse
					}
					item.ArtistIDs = append(item.ArtistIDs, "spotify:artist:"+a.ID)
					if item.Artist != "" {
						item.Artist += ", "
					}
					item.Artist += a.Name
				}
				out = append(out, item)
			}
		} else {
			for _, v := range *body.Artists.Items {
				if v.ID == "" || v.Name == "" {
					return nil, artistItemError
				}
				id := "spotify:artist:" + v.ID
				if seen[id] {
					continue
				}
				seen[id] = true
				out = append(out, music.SavedItem{ID: id, Name: v.Name, ImageURL: imageURL(v.Images)})
			}
		}
		next := body.Next
		if kind == artistKind {
			next = body.Artists.Next
		}
		if next == nil || *next == "" {
			return out, nil
		}
		if n == 0 || page == 39 {
			if kind == artistKind {
				return nil, artistPageError
			}
			return nil, errResponse
		}
		if kind == savedAlbumsKind && !validNext(*next, path) {
			return nil, errResponse
		}
		if kind == savedAlbumsKind {
			q, _ := url.Parse(*next)
			params := q.Query()
			offset, e := strconv.Atoi(params.Get("offset"))
			if e != nil || offset != (page+1)*50 || params.Get("limit") != "50" || len(params) != 2 {
				return nil, errResponse
			}
		} else {
			cursor, ok := artistNextCursor(*next)
			if !ok || seenAfter[cursor] {
				return nil, artistPageError
			}
			seenAfter[cursor] = true
		}
		raw = *next
	}
	if kind == artistKind {
		return nil, artistPageError
	}
	return nil, errResponse
}

const artistAlbumGroups = "album,single,compilation"

// artistRelease includes only album-level credits, never track-level features or
// uncredited entries. Spotify's artist albums response supplies album artists.
func artistRelease(group string, artists []struct{ ID, Name string }, artistID string) bool {
	switch group {
	case "", "album", "single", "compilation": // Some legacy responses omit album_group.
	default:
		return false
	}
	for _, artist := range artists {
		if artist.ID == artistID {
			return true
		}
	}
	return false
}

// DiscoverArtistAlbums returns an explicitly followed artist's full discography,
// not saved-album membership. AddedAt is intentionally left unset.
func (c *Client) DiscoverArtistAlbums(ctx context.Context, nativeAccount, artistURI string) ([]music.SavedItem, error) {
	const prefix = "spotify:artist:"
	if !strings.HasPrefix(artistURI, prefix) || len(artistURI) != len(prefix)+22 {
		return nil, ErrConfig
	}
	id := strings.TrimPrefix(artistURI, prefix)
	for _, ch := range id {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
			return nil, ErrConfig
		}
	}
	token, e := c.token(ctx, nativeAccount)
	if e != nil {
		return nil, e
	}
	path := "/v1/artists/" + id + "/albums"
	raw := "https://api.spotify.com" + path + "?include_groups=" + artistAlbumGroups + "&limit=10&offset=0"
	out := []music.SavedItem{}
	seen := map[string]bool{}
	offset := 0
	pageError := func(page int, stage string) error {
		return fmt.Errorf("%w: artist albums page %d %s", errResponse, page, stage)
	}
	for page := range 100 {
		current, limit, ok := artistAlbumsURL(raw, path, offset)
		if !ok {
			return nil, pageError(page+1, "pagination")
		}
		var body struct {
			Items *[]*struct {
				ID, Name   string
				AlbumGroup string `json:"album_group"`
				Artists    []struct{ ID, Name string }
				Images     []providerImage `json:"images"`
			} `json:"items"`
			Next   *string `json:"next"`
			Offset *int    `json:"offset"`
			Limit  *int    `json:"limit"`
			Total  *int    `json:"total"`
		}
		if e := c.get(ctx, raw, token, &body); e != nil {
			if errors.Is(e, errResponse) {
				return nil, pageError(page+1, "decode")
			}
			return nil, e
		}
		if body.Items == nil {
			return nil, pageError(page+1, "items")
		}
		if body.Offset != nil && *body.Offset != current || body.Limit != nil && *body.Limit != limit || body.Total != nil && *body.Total < 0 {
			return nil, pageError(page+1, "pagination")
		}
		if len(*body.Items) > limit {
			return nil, pageError(page+1, "pagination")
		}
		for _, album := range *body.Items {
			if album == nil || album.Name == "" {
				continue // Takedown or unavailable entry; retain neighboring releases.
			}
			if album.ID == "" {
				return nil, pageError(page+1, "identity")
			}
			if seen[album.ID] || !artistRelease(album.AlbumGroup, album.Artists, id) {
				continue
			}
			if len(out) == 1000 {
				return nil, pageError(page+1, "pagination")
			}
			item := music.SavedItem{ID: "spotify:album:" + album.ID, Name: album.Name, ImageURL: imageURL(album.Images)}
			for _, artist := range album.Artists {
				if artist.ID != "" {
					item.ArtistIDs = append(item.ArtistIDs, "spotify:artist:"+artist.ID)
				}
				if artist.Name != "" {
					if item.Artist != "" {
						item.Artist += ", "
					}
					item.Artist += artist.Name
				}
			}
			seen[album.ID] = true
			out = append(out, item)
		}
		if body.Next == nil || *body.Next == "" {
			return out, nil
		}
		if len(*body.Items) == 0 || page == 99 {
			return nil, pageError(page+1, "pagination")
		}
		offset = current + limit
		if _, _, ok := artistAlbumsURL(*body.Next, path, offset); !ok {
			return nil, pageError(page+1, "pagination")
		}
		// The next link is validated but never followed verbatim: omitted groups
		// would otherwise default to all groups, including guest appearances.
		raw = "https://api.spotify.com" + path + "?include_groups=" + artistAlbumGroups + "&limit=10&offset=" + strconv.Itoa(offset)
	}
	return nil, pageError(100, "pagination")
}

// DiscoverArtistAlbumPage fetches exactly one page of an explicitly selected artist's
// releases. A missing response limit is treated as the requested limit (10).
// NextOffset follows the provider's validated cursor, not the number of usable albums.
func (c *Client) DiscoverArtistAlbumPage(ctx context.Context, nativeAccount, artistURI string, offset int) (music.AlbumPage, error) {
	var zero music.AlbumPage
	const prefix = "spotify:artist:"
	if !strings.HasPrefix(artistURI, prefix) || len(artistURI) != len(prefix)+22 || offset < 0 || offset > 990 || offset%10 != 0 {
		return zero, ErrConfig
	}
	id := strings.TrimPrefix(artistURI, prefix)
	for _, ch := range id {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
			return zero, ErrConfig
		}
	}
	token, err := c.token(ctx, nativeAccount)
	if err != nil {
		return zero, err
	}
	pageError := func(stage string) error {
		return fmt.Errorf("%w: artist albums page %d %s", errResponse, offset/10+1, stage)
	}
	path := "/v1/artists/" + id + "/albums"
	raw := "https://api.spotify.com" + path + "?include_groups=" + artistAlbumGroups + "&limit=10&offset=" + strconv.Itoa(offset)
	var body struct {
		Items *[]*struct {
			ID, Name   string
			AlbumGroup string `json:"album_group"`
			Artists    []struct{ ID, Name string }
			Images     []providerImage `json:"images"`
		} `json:"items"`
		Next   *string `json:"next"`
		Offset *int    `json:"offset"`
		Limit  *int    `json:"limit"`
		Total  *int    `json:"total"`
	}
	if err := c.get(ctx, raw, token, &body); err != nil {
		if errors.Is(err, errResponse) {
			return zero, pageError("decode")
		}
		return zero, err
	}
	if body.Items == nil {
		return zero, pageError("items")
	}
	if body.Offset != nil && *body.Offset != offset || body.Limit != nil && (*body.Limit < 1 || *body.Limit > 10) || body.Total != nil && *body.Total < 0 || len(*body.Items) > 10 {
		return zero, pageError("pagination")
	}
	page := music.AlbumPage{ArtistURI: artistURI, Albums: []music.SavedItem{}, Offset: offset, NextOffset: -1, Complete: true}
	seen := make(map[string]bool)
	for _, album := range *body.Items {
		if album == nil || album.Name == "" {
			continue // Unavailable entries still occupy provider paging positions.
		}
		if album.ID == "" {
			return zero, pageError("identity")
		}
		if seen[album.ID] || !artistRelease(album.AlbumGroup, album.Artists, id) {
			continue
		}
		item := music.SavedItem{ID: "spotify:album:" + album.ID, Name: album.Name, ImageURL: imageURL(album.Images)}
		for _, artist := range album.Artists {
			if artist.ID != "" {
				item.ArtistIDs = append(item.ArtistIDs, "spotify:artist:"+artist.ID)
			}
			if artist.Name != "" {
				if item.Artist != "" {
					item.Artist += ", "
				}
				item.Artist += artist.Name
			}
		}
		seen[album.ID] = true
		page.Albums = append(page.Albums, item)
	}
	if body.Next != nil && *body.Next != "" {
		if len(*body.Items) == 0 || offset == 990 {
			return zero, pageError("pagination")
		}
		next, _, ok := artistAlbumsURL(*body.Next, path, offset+10)
		if !ok || next > 990 {
			return zero, pageError("pagination")
		}
		page.NextOffset, page.Complete = next, false
	}
	page.CheckedAt = time.Now()
	page.Scope = "artist-releases-v1"
	return page, nil
}

// artistAlbumsURL rejects redirected or mutated pagination before sending a bearer token.
func artistAlbumsURL(raw, path string, expected int) (int, int, bool) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != spotifyScheme || u.Host != spotifyAPIHost || u.User != nil || u.Opaque != "" || u.Path != path || u.EscapedPath() != path || strings.Contains(raw, "#") {
		return 0, 0, false
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(q["offset"]) != 1 || len(q) > 4 {
		return 0, 0, false
	}
	for key, values := range q {
		if len(values) != 1 {
			return 0, 0, false
		}
		switch key {
		case "offset", "limit", "include_groups", "market":
		default:
			return 0, 0, false
		}
	}
	if groups, present := q["include_groups"]; present {
		seen := map[string]bool{}
		for _, group := range strings.Split(groups[0], ",") {
			switch group {
			case "album", "single", "compilation":
			default:
				return 0, 0, false
			}
			if seen[group] {
				return 0, 0, false
			}
			seen[group] = true
		}
		if len(seen) != 3 {
			return 0, 0, false
		}
	}
	if market, present := q["market"]; present {
		if len(market[0]) != 2 || market[0][0] < 'A' || market[0][0] > 'Z' || market[0][1] < 'A' || market[0][1] > 'Z' {
			return 0, 0, false
		}
	}
	limit := 5
	if values, present := q["limit"]; present {
		limit, e = strconv.Atoi(values[0])
		if e != nil || limit < 1 || limit > 10 {
			return 0, 0, false
		}
	}
	offset, e := strconv.Atoi(q.Get("offset"))
	if e != nil || offset < 0 || offset != expected {
		return 0, 0, false
	}
	return offset, limit, true
}

func random() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", errResponse
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type callbackResult struct {
	code string
	err  error
}

// Authorize runs only on explicit invocation. showURL is invoked after binding;
// the caller decides if/how to open it. The listener and Serve goroutine are joined.
func (c *Client) Authorize(ctx context.Context, account string, showURL func(string)) error {
	if account == "" || showURL == nil {
		return ErrConfig
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return ErrConfig
	}
	flow, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	verifier, e := random()
	if e != nil {
		return e
	}
	state, e := random()
	if e != nil {
		return e
	}
	challenge := sha256.Sum256([]byte(verifier))
	registered, _ := url.Parse(c.cfg.RedirectURI)
	host := registered.Hostname()
	bindPort := registered.Port()
	if bindPort == "" {
		bindPort = "0"
	}
	listener, e := (&net.ListenConfig{}).Listen(flow, "tcp", net.JoinHostPort(host, bindPort))
	if e != nil {
		return ErrConfig
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return ErrConfig
	}
	port := tcpAddr.Port
	redirect := (&url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: registered.Path}).String()
	redirectHost := net.JoinHostPort(host, strconv.Itoa(port))
	results := make(chan callbackResult, 1)
	var accepted atomic.Bool
	server := &http.Server{ReadHeaderTimeout: 3 * time.Second, MaxHeaderBytes: 8192, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		invalid := func(reason string) { http.Error(w, "Invalid callback "+reason, http.StatusBadRequest) }
		if r.Method != http.MethodGet {
			invalid("method")
			return
		}
		if r.Host != redirectHost || r.URL.Path != registered.Path || r.URL.EscapedPath() != registered.Path || r.URL.Fragment != "" {
			invalid("path")
			return
		}
		if len(r.URL.String()) > 4096 || len(r.URL.RawQuery) > 2048 {
			invalid("parameters")
			return
		}
		q, e := url.ParseQuery(r.URL.RawQuery)
		pairs := 0
		if e == nil {
			for key, values := range q {
				pairs += len(values)
				if len(key) > 64 {
					e = errResponse
				}
				for _, value := range values {
					if len(value) > 1024 {
						e = errResponse
					}
				}
			}
		}
		if e != nil || pairs > 8 {
			invalid("parameters")
			return
		}
		states := q["state"]
		if len(states) != 1 || len(states[0]) != len(state) || subtle.ConstantTimeCompare([]byte(states[0]), []byte(state)) != 1 {
			invalid("state")
			return
		}
		codes, failures := q["code"], q["error"]
		if len(codes) > 1 || len(failures) > 1 || (len(codes) != 0 && len(failures) != 0) ||
			(len(codes) == 1 && codes[0] == "") || (len(failures) == 1 && failures[0] == "") ||
			(len(codes) == 0 && len(failures) == 0) {
			invalid("parameters")
			return
		}
		if !accepted.CompareAndSwap(false, true) {
			invalid("parameters")
			return
		}
		result := callbackResult{}
		if len(failures) == 1 {
			result.err = ErrAuthorizationFailed
			if failures[0] == "access_denied" {
				result.err = ErrAuthorizationDenied
			}
			_, _ = io.WriteString(w, "Authorization was not granted. Return to the app.\n")
		} else {
			result.code = codes[0]
			_, _ = io.WriteString(w, "You may return to the application.\n")
		}
		results <- result
	})}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	defer func() { _ = server.Close(); <-done }()
	q := url.Values{oauthClientIDParam: {c.cfg.ClientID}, "response_type": {"code"}, "redirect_uri": {redirect}, "scope": {scopes}, "state": {state}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}}
	showURL("https://accounts.spotify.com/authorize?" + q.Encode())
	var result callbackResult
	select {
	case result = <-results:
	case <-flow.Done():
		return flow.Err()
	}
	if result.err != nil {
		return result.err
	}
	work, release, e := c.admitToken(flow)
	if e != nil {
		return e
	}
	defer release()
	v := url.Values{"grant_type": {"authorization_code"}, "code": {result.code}, "redirect_uri": {redirect}, oauthClientIDParam: {c.cfg.ClientID}, "code_verifier": {verifier}}
	t, e := c.postToken(work, v)
	if e != nil {
		return e
	}
	if !hasScopes(t.Scope) || t.RefreshToken == "" {
		return ErrOAuthRequired
	}
	immutableID, userID, e := c.identity(work, t.AccessToken)
	if e != nil {
		return e
	}
	if userID != account {
		return ErrAccountMismatch
	}
	g := grant{Version: 1, ClientID: c.cfg.ClientID, NativeAccount: account, APIAccountID: immutableID, UserID: userID, AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, ExpiresAt: time.Now().Add(time.Duration(t.ExpiresIn) * time.Second), Scope: t.Scope}
	if e = c.save(work, account, g); e != nil {
		return e
	}
	if e = work.Err(); e != nil {
		return e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrConfig
	}
	c.grants[account] = g
	return nil
}
