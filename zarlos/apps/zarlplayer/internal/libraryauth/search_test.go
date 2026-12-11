package libraryauth_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const catalogID = "0123456789ABCDEFGHIJKL"

func catalogGroup(items, next string, offset int) string {
	return fmt.Sprintf(`{"items":%s,"next":%s,"offset":%d,"limit":10,"total":30}`, items, next, offset)
}

func catalogBody(offset int, artist, album, track, next string) string {
	return fmt.Sprintf(`{"artists":%s,"albums":%s,"tracks":%s}`, catalogGroup(artist, next, offset), catalogGroup(album, `null`, offset), catalogGroup(track, `null`, offset))
}

func TestSearchCatalogQueryAndMetadata(t *testing.T) {
	calls := 0
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.spotify.com" || r.URL.Path != "/v1/search" || r.Header.Get("Authorization") != "Bearer private-access" {
			t.Errorf("unsafe request: %s", r.URL.Redacted())
		}
		q := r.URL.Query()
		if q.Get("q") != `a & b/é` || q.Get("type") != "artist,album,track" || q.Get("limit") != "10" || q.Get("offset") != "0" || len(q) != 4 || !strings.Contains(r.URL.RawQuery, "q=a+%26+b%2F%C3%A9") {
			t.Errorf("query: %q", r.URL.RawQuery)
		}
		artist := `[null,{"id":"` + catalogID + `","name":"Act","images":[{"url":"https://i.scdn.co/image/act","width":300,"height":300}]}]`
		album := `[{"id":"` + catalogID + `","name":"Record","release_date":"2025-01-01","artists":[{"id":"` + catalogID + `","name":"Act"}]}]`
		track := `[{"id":"` + catalogID + `","name":"Song","duration_ms":12345,"artists":[{"id":"` + catalogID + `","name":"Act"}],"album":{"id":"` + catalogID + `","name":"Record","release_date":"2025-01-01"}},{"id":"bad","name":"Removed","is_playable":false}]`
		return response(200, catalogBody(0, artist, album, track, `null`)), nil
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	page, err := c.SearchCatalog(t.Context(), "user", "  a & b/é  ", 0)
	if err != nil || calls != 1 || !page.Complete || page.NextOffset != -1 || len(page.Artists) != 1 || len(page.Albums) != 1 || len(page.Tracks) != 1 {
		t.Fatalf("page %+v calls %d err %v", page, calls, err)
	}
	if page.Artists[0].Ref != (music.Ref{Kind: music.ARTIST, ID: "spotify:artist:" + catalogID}) || page.Albums[0].Artist != "Act" || page.Albums[0].Released != "2025-01-01" || page.Tracks[0].AlbumURI != "spotify:album:"+catalogID || page.Tracks[0].DurationMS != 12345 || len(page.Tracks[0].Artists) != 1 || !page.Tracks[0].AddedAt.IsZero() || !page.Tracks[0].MetadataCheckedAt.IsZero() {
		t.Fatalf("metadata %+v", page)
	}
}

func TestSearchCatalogRejectsInvalidInputBeforeIO(t *testing.T) {
	c, _ := setup(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected network")
		return nil, errors.New("unexpected network")
	})
	for _, tc := range []struct {
		query  string
		offset int
	}{{" ", 0}, {"bad\nquery", 0}, {strings.Repeat("a", 513), 0}, {string([]byte{0xff}), 0}, {"good", -1}, {"good", 11}, {"good", 1010}} {
		_, err := c.SearchCatalog(t.Context(), "user", tc.query, tc.offset)
		if !errors.Is(err, music.ErrCatalogQueryInvalid) {
			t.Errorf("%q %d: %v", tc.query, tc.offset, err)
		}
	}
}

func TestSearchCatalogPagingValidation(t *testing.T) {
	query := "hello"
	valid := "https://api.spotify.com/v1/search?" + url.Values{"q": {query}, "type": {"artist,album,track"}, "limit": {"10"}, "offset": {"20"}}.Encode()
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"next", catalogBody(10, `[null]`, `[]`, `[]`, strconvQuote(valid)), true},
		{"empty", catalogBody(10, `[]`, `[]`, `[]`, `null`), true},
		{"missing group", `{"artists":{},"albums":{}}`, false},
		{"missing items", `{"artists":{"offset":10,"limit":10,"total":1},"albums":{},"tracks":{}}`, false},
		{"bad id", catalogBody(10, `[{"id":"bad","name":"Act"}]`, `[]`, `[]`, `null`), false},
		{"null paging", catalogBody(10, `[]`, `[]`, `[]`, `""`), false},
		{"wrong offset", catalogBody(10, `[null]`, `[]`, `[]`, strconvQuote(strings.Replace(valid, "offset=20", "offset=10", 1))), false},
		{"wrong host", catalogBody(10, `[null]`, `[]`, `[]`, strconvQuote(strings.Replace(valid, "api.spotify.com", "evil.example", 1))), false},
		{"oversized", catalogBody(10, `[`+strings.Repeat(`null,`, 10)+`null]`, `[]`, `[]`, `null`), false},
		{"invalid json", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c, m := setup(t, func(r *http.Request) (*http.Response, error) { calls++; return response(200, tc.body), nil })
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			page, err := c.SearchCatalog(t.Context(), "user", query, 10)
			if calls != 1 || (err == nil) != tc.valid {
				t.Fatalf("page %+v calls %d err %v", page, calls, err)
			}
			if tc.valid && tc.name == "next" && (page.NextOffset != 20 || page.Complete) {
				t.Fatalf("paging %+v", page)
			}
		})
	}
}

func TestSearchCatalogStatusesAuthorizationAndCancellation(t *testing.T) {
	for _, code := range []int{403, 429} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			c, m := setup(t, func(r *http.Request) (*http.Response, error) {
				resp := response(code, "private content")
				if code == 429 {
					resp.Header.Set("Retry-After", "2")
				}
				return resp, nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			_, err := c.SearchCatalog(t.Context(), "user", "hello", 0)
			var h *libraryauth.HTTPError
			if !errors.As(err, &h) || h.Status != code || h.Operation != "catalog search" || strings.Contains(err.Error(), "private") || (code == 429 && !h.RetryAfterPresent) {
				t.Fatalf("status: %v", err)
			}
		})
	}
	c, _ := setup(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected network")
		return nil, errors.New("unexpected network")
	})
	if _, err := c.SearchCatalog(t.Context(), "user", "hello", 0); !errors.Is(err, libraryauth.ErrOAuthRequired) {
		t.Fatalf("auth %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.SearchCatalog(ctx, "user", "hello", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled %v", err)
	}
}

func TestSearchCatalogInFlightCancellation(t *testing.T) {
	entered := make(chan struct{})
	c, m := setup(t, func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	seed(t, c, m, "user", time.Now().Add(time.Hour))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.SearchCatalog(ctx, "user", "hello", 0); done <- err }()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight cancellation: %v", err)
	}
}

func TestSearchCatalogProviderNextVariants(t *testing.T) {
	const query = "hello"
	makeNext := func(values url.Values) string {
		return "https://api.spotify.com/v1/search?" + values.Encode()
	}
	cases := []struct {
		name, group string
		params      url.Values
		offset      int
		wantNext    int
		valid       bool
	}{
		{"artist only", "artists", url.Values{"q": {query}, "type": {"artist"}, "limit": {"10"}, "offset": {"20"}}, 10, 20, true},
		{"album subset", "albums", url.Values{"query": {query}, "type": {"album,track"}, "limit": {"10"}, "offset": {"20"}, "market": {"US"}}, 10, 20, true},
		{"track with extra", "tracks", url.Values{"query": {query}, "type": {"track"}, "limit": {"10"}, "offset": {"20"}, "include_external": {"audio"}}, 10, 20, true},
		{"last page", "tracks", url.Values{"q": {query}, "type": {"track"}, "limit": {"10"}, "offset": {"1010"}}, 1000, -1, true},
		{"different group", "albums", url.Values{"q": {query}, "type": {"artist,album"}, "limit": {"10"}, "offset": {"20"}}, 10, 20, true},
		{"wrong group", "albums", url.Values{"q": {query}, "type": {"artist,track"}, "limit": {"10"}, "offset": {"20"}}, 10, -1, false},
		{"other query", "artists", url.Values{"q": {"other"}, "type": {"artist"}, "limit": {"10"}, "offset": {"20"}}, 10, -1, false},
		{"duplicate alias", "artists", url.Values{"q": {query}, "query": {query}, "type": {"artist"}, "limit": {"10"}, "offset": {"20"}}, 10, -1, false},
		{"duplicate parameter", "artists", url.Values{"q": {query}, "type": {"artist"}, "limit": {"10"}, "offset": {"20"}, "market": {"US", "GB"}}, 10, -1, false},
		{"duplicate type", "artists", url.Values{"q": {query}, "type": {"artist,artist"}, "limit": {"10"}, "offset": {"20"}}, 10, -1, false},
		{"unknown type", "artists", url.Values{"q": {query}, "type": {"artist,show"}, "limit": {"10"}, "offset": {"20"}}, 10, -1, false},
		{"unexpected parameter", "artists", url.Values{"q": {query}, "type": {"artist"}, "limit": {"10"}, "offset": {"20"}, "redirect": {"evil"}}, 10, -1, false},
		{"wrong offset", "artists", url.Values{"q": {query}, "type": {"artist"}, "limit": {"10"}, "offset": {"30"}}, 10, -1, false},
		{"wrong limit", "artists", url.Values{"q": {query}, "type": {"artist"}, "limit": {"20"}, "offset": {"20"}}, 10, -1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c, m := setup(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "api.spotify.com" || r.URL.Path != "/v1/search" || r.URL.Query().Get("offset") != strconv.Itoa(tc.offset) || r.URL.Query().Get("q") != query {
					t.Errorf("request followed provider URL: %s", r.URL.Redacted())
				}
				group := func(kind string) string {
					next := `null`
					total := 1
					if tc.group == kind {
						next = strconvQuote(makeNext(tc.params))
						total = 10000
					}
					return fmt.Sprintf(`{"items":[null],"next":%s,"offset":%d,"limit":10,"total":%d}`, next, tc.offset, total)
				}
				return response(200, fmt.Sprintf(`{"artists":%s,"albums":%s,"tracks":%s}`, group("artists"), group("albums"), group("tracks"))), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			page, err := c.SearchCatalog(t.Context(), "user", query, tc.offset)
			if calls != 1 || (err == nil) != tc.valid {
				t.Fatalf("page %+v calls %d err %v", page, calls, err)
			}
			if tc.valid && (page.NextOffset != tc.wantNext || page.Complete != (tc.wantNext == -1)) {
				t.Fatalf("paging %+v", page)
			}
		})
	}
}

func TestSearchCatalogRejectsUnsafeNext(t *testing.T) {
	base := "https://api.spotify.com/v1/search?" + url.Values{"q": {"hello"}, "type": {"artist"}, "limit": {"10"}, "offset": {"20"}}.Encode()
	for _, tc := range []struct{ name, next string }{
		{"off origin", strings.Replace(base, "api.spotify.com", "evil.example", 1)},
		{"userinfo", strings.Replace(base, "api.spotify.com", "evil.example@api.spotify.com", 1)},
		{"http", strings.Replace(base, "https://", "http://", 1)},
		{"port", strings.Replace(base, "api.spotify.com", "api.spotify.com:443", 1)},
		{"encoded path", strings.Replace(base, "/v1/search", "/v1/%73earch", 1)},
		{"fragment", base + "#ignored"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c, m := setup(t, func(*http.Request) (*http.Response, error) {
				calls++
				return response(200, catalogBody(10, `[null]`, `[]`, `[]`, strconvQuote(tc.next))), nil
			})
			seed(t, c, m, "user", time.Now().Add(time.Hour))
			if _, err := c.SearchCatalog(t.Context(), "user", "hello", 10); err == nil || calls != 1 {
				t.Fatalf("unsafe next: calls %d err %v", calls, err)
			}
		})
	}
}
