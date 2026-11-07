package libraryauth_test

import (
	"net/http"
	"strconv"
	"testing"
)

func TestSavedProviderImages(t *testing.T) {
	calls := 0
	c := imageClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Path {
		case "/v1/me/albums":
			return imageResponse(200, `{"items":[{"added_at":"2025-01-02T03:04:05Z","album":{"id":"A","name":"Record","artists":[{"id":"X","name":"Act"}],"images":[{"url":"http://i.scdn.co/no"},{"url":"https://i.scdn.co/image/album"}]}},{"added_at":"2025-01-02T03:04:05Z","album":{"id":"B","name":"No image","images":[{"url":"https://i.scdn.co.evil.test/image"}]}}],"next":null}`), nil
		case "/v1/me/following":
			return imageResponse(200, `{"artists":{"items":[{"id":"X","name":"Act","images":[{"url":"https://mosaic.scdn.co/image/artist"}]},{"id":"Y","name":"No image","images":[{"url":"https://evil.test/artist"}]}],"next":null}}`), nil
		case "/v1/artists/XXXXXXXXXXXXXXXXXXXXXX/albums":
			return imageResponse(200, `{"items":[{"id":"D","name":"Release","artists":[{"id":"XXXXXXXXXXXXXXXXXXXXXX","name":"Act"}],"images":[{"url":"https://a.spotifycdn.com/discography"}]},{"id":"E","name":"Unsafe","artists":[{"id":"XXXXXXXXXXXXXXXXXXXXXX"}],"images":[{"url":"https://spotifycdn.com@evil.test/image"}]}],"next":null}`), nil
		default:
			t.Errorf("unexpected request %s", r.URL)
			return imageResponse(500, ""), nil
		}
	})
	albums, err := c.DiscoverSaved(t.Context(), "user", "albums")
	if err != nil || len(albums) != 2 || albums[0].ImageURL != "https://i.scdn.co/image/album" || albums[1].ImageURL != "" || len(albums[0].ArtistIDs) != 1 {
		t.Fatalf("albums %#v %v", albums, err)
	}
	artists, err := c.DiscoverSaved(t.Context(), "user", "artists")
	if err != nil || len(artists) != 2 || artists[0].ImageURL != "https://mosaic.scdn.co/image/artist" || artists[1].ImageURL != "" {
		t.Fatalf("artists %#v %v", artists, err)
	}
	discography, err := c.DiscoverArtistAlbums(t.Context(), "user", "spotify:artist:XXXXXXXXXXXXXXXXXXXXXX")
	if err != nil || len(discography) != 2 || discography[0].ImageURL != "https://a.spotifycdn.com/discography" || discography[1].ImageURL != "" || !discography[0].AddedAt.IsZero() {
		t.Fatalf("discography %#v %v", discography, err)
	}
	if calls != 3 {
		t.Fatalf("unexpected extra endpoint calls: %d", calls)
	}
}

func TestImageURLValidation(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"https://i.scdn.co/image/1", "https://i.scdn.co/image/1"},
		{"https://mosaic.scdn.co/image/1", "https://mosaic.scdn.co/image/1"},
		{"https://spotifycdn.com/image/1", "https://spotifycdn.com/image/1"},
		{"https://a.spotifycdn.com/image/1", "https://a.spotifycdn.com/image/1"},
		{"http://i.scdn.co/image/1", ""},
		{"https://i.scdn.co.evil.test/image/1", ""},
		{"https://spotifycdn.com@evil.test/image/1", ""},
		{"https://i.scdn.co:444/image/1", ""},
		{"https://i.scdn.co/", "https://i.scdn.co/"},
		{"https://i.scdn.co/image/1#frag", ""},
		{" https://i.scdn.co/image/1", ""},
		{"javascript:alert(1)", ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			c := imageClient(t, func(*http.Request) (*http.Response, error) {
				return imageResponse(http.StatusOK, `{"items":[{"added_at":"2025-01-02T03:04:05Z","album":{"id":"A","name":"Record","images":[{"url":`+strconv.Quote(tc.raw)+`}]}}],"next":null}`), nil
			})
			items, err := c.DiscoverSaved(t.Context(), "user", "albums")
			if err != nil || len(items) != 1 || items[0].ImageURL != tc.want {
				t.Fatalf("items=%+v err=%v want image=%q", items, err, tc.want)
			}
		})
	}
}
