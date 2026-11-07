package libraryauth_test

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

const testArtistID = "0123456789abcdefghijKL"
const testArtistURI = "spotify:artist:" + testArtistID
const artistAlbumGroups = "album,single,compilation"

func TestArtistAlbumPageOneRequestAndMetadata(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "api.spotify.com" || r.URL.Path != "/v1/artists/"+testArtistID+"/albums" || r.Header.Get("Authorization") != "Bearer private-access" || r.URL.Query().Get("limit") != "10" || r.URL.Query().Get("offset") != "0" || r.URL.Query().Get("include_groups") != artistAlbumGroups || len(r.URL.Query()) != 3 {
			t.Errorf("unexpected artist page request: %s", r.URL)
		}
		next := "https://api.spotify.com" + r.URL.Path + "?include_groups=" + artistAlbumGroups + "&limit=10&offset=10"
		return imageResponse(200, `{"items":[null,{"id":"A","name":""},{"id":"B","name":"Release","artists":[{"id":"`+testArtistID+`","name":"First"},{"id":"Y","name":"Second"}],"images":[{"url":"https://i.scdn.co/small","width":32,"height":32},{"url":"https://a.spotifycdn.com/large","width":300,"height":300}]},{"id":"B","name":"Duplicate"}],"offset":0,"limit":10,"next":`+strconv.Quote(next)+`}`), nil
	})
	start := time.Now()
	page, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 0)
	if err != nil || calls != 1 || page.Complete || page.NextOffset != 10 || page.Offset != 0 || page.ArtistURI != testArtistURI || page.CheckedAt.Before(start) || page.CheckedAt.After(time.Now()) || len(page.Albums) != 1 {
		t.Fatalf("page %#v err %v calls %d", page, err, calls)
	}
	album := page.Albums[0]
	if album.ID != "spotify:album:B" || album.Name != "Release" || album.Artist != "First, Second" || strings.Join(album.ArtistIDs, ",") != testArtistURI+",spotify:artist:Y" || album.ImageURL != "https://a.spotifycdn.com/large" || !album.AddedAt.IsZero() {
		t.Fatalf("album %#v", album)
	}
}

func TestArtistAlbumPageOffsetAndEmptyFinal(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("offset") != "10" {
			t.Errorf("offset: %s", r.URL)
		}
		return imageResponse(200, `{"items":[],"offset":10,"limit":10,"next":null}`), nil
	})
	page, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 10)
	if err != nil || calls != 1 || page.Scope != "artist-releases-v1" || !page.Complete || page.NextOffset != -1 || page.Offset != 10 || page.CheckedAt.IsZero() || len(page.Albums) != 0 {
		t.Fatalf("page %#v err %v calls %d", page, err, calls)
	}
}

func TestArtistAlbumPageRejectsInvalidNextAndBody(t *testing.T) {
	base := "https://api.spotify.com/v1/artists/" + testArtistID + "/albums?include_groups=" + artistAlbumGroups + "&limit=10&offset=10"
	for _, next := range []string{strings.Replace(base, "api.spotify.com", "evil.example", 1), strings.Replace(base, testArtistID, "XXXXXXXXXXXXXXXXXXXXXX", 1), strings.Replace(base, "offset=10", "offset=20", 1), base + "&offset=10", strings.Replace(base, "limit=10", "limit=11", 1), strings.Replace(base, "https:", "http:", 1)} {
		t.Run(next, func(t *testing.T) {
			testContext := t.Context()
			calls := 0
			c := imageClient(t, func(*http.Request) (*http.Response, error) {
				calls++
				return imageResponse(200, `{"items":[{"id":"A","name":"Good"}],"offset":0,"limit":10,"next":`+strconv.Quote(next)+`}`), nil
			})
			page, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 0)
			if err == nil || !strings.Contains(err.Error(), "page 1 pagination") || strings.Contains(err.Error(), next) || calls != 1 || !page.CheckedAt.IsZero() {
				t.Fatalf("page %#v err %v calls %d", page, err, calls)
			}
		})
	}
	for _, body := range []string{`{}`, `{"items":null}`, `{"items":[{"id":"A","name":"Good"}],"offset":10}`, `{"items":[],"limit":11}`, `{"items":[{"name":"Good"}]}`, `{"items":[],"next":` + strconv.Quote(base) + `}`} {
		t.Run(body, func(t *testing.T) {
			testContext := t.Context()
			c := imageClient(t, func(*http.Request) (*http.Response, error) { return imageResponse(200, body), nil })
			if _, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 0); err == nil {
				t.Fatal(err)
			}
		})
	}
}

func TestArtistAlbumPageAuthorizationStatusAndBounds(t *testing.T) {
	testContext := t.Context()
	calls := 0
	status := 403
	c := imageClient(t, func(*http.Request) (*http.Response, error) { calls++; return imageResponse(status, "secret body"), nil })
	unseeded, err := libraryauth.New(libraryauth.Config{Profile: "test-profile", Store: &imageStore{grants: map[string]string{}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unseeded.Close() })
	if _, err := unseeded.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 0); !errors.Is(err, libraryauth.ErrOAuthRequired) {
		t.Fatal(err)
	}
	for _, offset := range []int{-10, 1, 1000} {
		if _, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, offset); !errors.Is(err, libraryauth.ErrConfig) {
			t.Fatalf("offset %d: %v", offset, err)
		}
	}
	for _, uri := range []string{"", "spotify:artist:short", testArtistURI + "x", "spotify:artist:0123456789abcdefghijK!"} {
		if _, err := c.DiscoverArtistAlbumPage(testContext, "user", uri, 0); !errors.Is(err, libraryauth.ErrConfig) {
			t.Fatalf("uri %q: %v", uri, err)
		}
	}
	if _, err := c.DiscoverArtistAlbumPage(testContext, "other", testArtistURI, 0); !errors.Is(err, libraryauth.ErrOAuthRequired) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(testContext)
	cancel()
	if _, err := c.DiscoverArtistAlbumPage(ctx, "user", testArtistURI, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	for _, code := range []int{403, 429} {
		status = code
		_, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 0)
		var httpErr *libraryauth.HTTPError
		if !errors.As(err, &httpErr) || httpErr.Status != code || strings.Contains(err.Error(), "secret body") {
			t.Fatalf("status %s: %v", strconv.Itoa(code), err)
		}
	}
	if calls != 2 {
		t.Fatalf("requests: %d", calls)
	}
}

// Even if the provider sends guest appearances despite the narrowed query,
// only albums whose album-level artists credit the requested ID are catalogued.
func TestArtistAlbumPageCreditsAndRawCursor(t *testing.T) {
	testContext := t.Context()
	calls := 0
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("include_groups") != artistAlbumGroups || r.URL.Query().Get("limit") != "10" {
			t.Errorf("unexpected catalog query: %s", r.URL)
		}
		next := "https://api.spotify.com" + r.URL.Path + "?offset=10"
		return imageResponse(200, `{"items":[{"id":"foreign","name":"Lil Wayne album","artists":[{"id":"lilwayne","name":"Lil Wayne"}],"tracks":{"items":[{"artists":[{"id":"`+testArtistID+`","name":"Kendrick Lamar"}]}]}},{"id":"own","name":"Kendrick album","album_group":"album","artists":[{"id":"`+testArtistID+`","name":"Kendrick Lamar"}]},{"id":"guest","name":"Guest appearance","album_group":"appears_on","artists":[{"id":"`+testArtistID+`"}]},{"id":"collab","name":"Co-credit","album_group":"single","artists":[{"id":"other"},{"id":"`+testArtistID+`"}]},{"id":"unknown","name":"Uncredited"}],"offset":0,"limit":10,"next":`+strconv.Quote(next)+`}`), nil
	})
	page, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 0)
	if err != nil || calls != 1 || page.Scope != "artist-releases-v1" || page.Complete || page.NextOffset != 10 || len(page.Albums) != 2 || page.Albums[0].ID != "spotify:album:own" || page.Albums[1].ID != "spotify:album:collab" {
		t.Fatalf("page %#v err %v calls %d", page, err, calls)
	}
}

func TestArtistAlbumPageRejectsAppearsOnNext(t *testing.T) {
	testContext := t.Context()
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		next := "https://api.spotify.com" + r.URL.Path + "?include_groups=album,single,compilation,appears_on&limit=10&offset=10"
		return imageResponse(200, `{"items":[],"next":`+strconv.Quote(next)+`}`), nil
	})
	if _, err := c.DiscoverArtistAlbumPage(testContext, "user", testArtistURI, 0); err == nil {
		t.Fatal(err)
	}
}
