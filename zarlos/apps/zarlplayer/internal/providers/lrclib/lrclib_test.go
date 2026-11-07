package lrclib_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/lrclib"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixture() music.Track {
	return music.Track{URI: "spotify:track:0123456789abcdefghijkl", Title: "L’amour & Light", Artist: "untrusted guess", Artists: []music.Artist{{URI: "spotify:artist:0123456789abcdefghijkl", Name: "Actual Artist"}}, Album: "An Album", DurationMS: 123400}
}
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

const identity = `"trackName":"L’amour & Light","artistName":"Actual Artist","albumName":"An Album","duration":123.4,`

func client(f roundTrip) *lrclib.LRCLIB {
	return &lrclib.LRCLIB{HTTPClient: &http.Client{Transport: f}}
}

func TestLookupPrivacyAndSynced(t *testing.T) {
	calls := 0
	c := client(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "lrclib.net" || r.URL.Path != "/api/get" || r.Method != http.MethodGet {
			t.Fatalf("unexpected endpoint: %v", r.URL)
		}
		q := r.URL.Query()
		if len(q) != 4 || q.Get("track_name") != "L’amour & Light" || q.Get("artist_name") != "Actual Artist" || q.Get("album_name") != "An Album" || q.Get("duration") != "123" {
			t.Fatalf("unexpected query: %v", q)
		}
		if strings.Contains(r.URL.String(), "spotify") || strings.Contains(r.URL.String(), "untrusted") || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Accept") != "application/json" || r.Header.Get("User-Agent") != "zarlamp/1.0 (+https://lrclib.net)" {
			t.Fatal("private metadata or incorrect headers")
		}
		return response(200, `{`+identity+`"syncedLyrics":"[ar:Actual Artist]\n[offset:-100]\n[00:01.50][00:03]L’amour!\n[00:02]Second\n[01:00:04.125]End"}`), nil
	})
	got, err := c.Lyrics(t.Context(), fixture())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || got.TrackURI != fixture().URI || got.Provider != "LRCLIB" || got.Source != "lrclib" || !got.Synced || len(got.Lines) != 4 {
		t.Fatalf("unexpected lyrics %+v", got)
	}
	if got.Lines[0].StartMS != 1400 || got.Lines[0].EndMS != 1900 || got.Lines[1].Text != "Second" || got.Lines[2].StartMS != 2900 || got.Lines[3].StartMS != 3604025 || got.Lines[3].EndMS != 0 {
		t.Fatalf("unexpected timing %+v", got.Lines)
	}
}
func TestPlainMalformedAndInstrumental(t *testing.T) {
	for _, tc := range []struct {
		body                 string
		instrumental, synced bool
		count                int
	}{
		{`{` + identity + `"syncedLyrics":"[00:xx]bad","plainLyrics":"Real\nwords"}`, false, false, 2},
		{`{` + identity + `"instrumental":true}`, true, false, 0},
	} {
		c := client(func(*http.Request) (*http.Response, error) { return response(200, tc.body), nil })
		got, err := c.Lyrics(t.Context(), fixture())
		if err != nil || got.Instrumental != tc.instrumental || got.Synced != tc.synced || len(got.Lines) != tc.count {
			t.Fatalf("lyrics %+v, %v", got, err)
		}
		if tc.count > 0 && (got.Lines[0].Text != "Real" || got.Lines[0].StartMS != 0) {
			t.Fatalf("fabricated timing: %+v", got.Lines)
		}
	}
}
func TestStatusesAndInvalidResponses(t *testing.T) {
	for _, tc := range []struct {
		status      int
		body, retry string
		want        error
		httpStatus  int
	}{
		{404, "", "", music.ErrLyricsUnavailable, 0},
		{403, "", "", nil, 403},
		{429, "", "120", nil, 429},
		{200, `<html>no</html>`, "", music.ErrLyricsInvalid, 0},
		{200, `{` + identity + `"plainLyrics":""}`, "", music.ErrLyricsUnavailable, 0},
		{200, `{"trackName":"Other","artistName":"Actual Artist","duration":123.4,"plainLyrics":"x"}`, "", music.ErrLyricsInvalid, 0},
		{200, `{"trackName":"L’amour & Light","artistName":"Actual Artist","duration":126,"plainLyrics":"x"}`, "", music.ErrLyricsInvalid, 0},
		{200, `{` + identity + `"plainLyrics":"` + strings.Repeat("x", 8193) + `"}`, "", music.ErrLyricsInvalid, 0},
	} {
		c := client(func(*http.Request) (*http.Response, error) {
			r := response(tc.status, tc.body)
			r.Header.Set("Retry-After", tc.retry)
			return r, nil
		})
		_, err := c.Lyrics(t.Context(), fixture())
		if tc.httpStatus != 0 {
			var h music.LyricsHTTPError
			if !errors.As(err, &h) || h.Status != tc.httpStatus || (tc.httpStatus == 429 && h.RetryAfter != 120*time.Second) {
				t.Fatalf("status %d: %v", tc.status, err)
			}
		} else if !errors.Is(err, tc.want) {
			t.Fatalf("status %d: %v, want %v", tc.status, err, tc.want)
		}
	}
}

func TestRetryAfterStatuses(t *testing.T) {
	future := time.Now().Add(120 * time.Second).UTC().Format(http.TimeFormat)
	for _, tc := range []struct {
		name, header string
		status       int
		want         time.Duration
		date         bool
	}{
		{"503 delta", "120", http.StatusServiceUnavailable, 120 * time.Second, false},
		{"503 date", future, http.StatusServiceUnavailable, 120 * time.Second, true},
		{"503 missing", "", http.StatusServiceUnavailable, 60 * time.Second, false},
		{"503 invalid", "not a date", http.StatusServiceUnavailable, 60 * time.Second, false},
		{"503 capped", "999999", http.StatusServiceUnavailable, 24 * time.Hour, false},
		{"429 unchanged", "120", http.StatusTooManyRequests, 120 * time.Second, false},
		{"other status unchanged", "120", http.StatusForbidden, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := client(func(*http.Request) (*http.Response, error) {
				r := response(tc.status, "secret response body token")
				if tc.header != "" {
					r.Header.Set("Retry-After", tc.header)
				}
				return r, nil
			})
			_, err := c.Lyrics(t.Context(), fixture())
			var h music.LyricsHTTPError
			if !errors.As(err, &h) || h.Status != tc.status || strings.Contains(err.Error(), "secret") {
				t.Fatalf("status %d: %v", tc.status, err)
			}
			if tc.date {
				if h.RetryAfter < tc.want-2*time.Second || h.RetryAfter > tc.want+time.Second {
					t.Fatalf("date retry-after: %v", h.RetryAfter)
				}
			} else if h.RetryAfter != tc.want {
				t.Fatalf("retry-after: got %v, want %v", h.RetryAfter, tc.want)
			}
		})
	}
}
func TestNoRedirectOrLeakyTransportError(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) {
		r := response(302, "")
		r.Header.Set("Location", "https://other.example/collect")
		return r, nil
	})
	_, err := c.Lyrics(t.Context(), fixture())
	var h music.LyricsHTTPError
	if !errors.As(err, &h) || h.Status != 302 {
		t.Fatalf("redirect: %v", err)
	}
	c = client(func(*http.Request) (*http.Response, error) { return nil, errors.New("secret URL token") })
	_, err = c.Lyrics(t.Context(), fixture())
	if strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Lyrics(ctx, fixture())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestLegacyArtistWholeAndVerifiedPreference(t *testing.T) {
	for _, verified := range []bool{false, true} {
		track := fixture()
		track.Artist = "A, B"
		track.Artists = nil
		want := "A, B"
		if verified {
			track.Artists = fixture().Artists
			want = "Actual Artist"
		}
		calls := 0
		c := client(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Query().Get("artist_name") != want {
				t.Fatalf("artist query: %q", r.URL.Query().Get("artist_name"))
			}
			return response(200, `{"trackName":"L’amour & Light","artistName":"`+want+`","duration":123.4,"plainLyrics":"words"}`), nil
		})
		got, err := c.Lyrics(t.Context(), track)
		if err != nil || calls != 1 || len(got.Lines) != 1 {
			t.Fatalf("verified=%v lyrics=%+v err=%v calls=%d", verified, got, err, calls)
		}
	}
}

func TestOtherProviderIdentityAndArtist(t *testing.T) {
	track := fixture()
	track.URI = "alt:track:OneCase"
	track.Artists = []music.Artist{{URI: "alt:artist:OneCase", Name: "Other Provider Artist"}}
	calls := 0
	c := client(func(r *http.Request) (*http.Response, error) {
		calls++
		q := r.URL.Query()
		if r.URL.Scheme != "https" || r.URL.Host != "lrclib.net" || r.URL.Path != "/api/get" || len(q) != 4 || q.Get("track_name") != track.Title || q.Get("artist_name") != "Other Provider Artist" || q.Get("album_name") != track.Album || q.Get("duration") != "123" || strings.Contains(r.URL.String(), "alt:") || q.Has("uri") || q.Has("track_uri") {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		return response(200, `{"trackName":"L’amour & Light","artistName":"Other Provider Artist","albumName":"An Album","duration":123.4,"plainLyrics":"words"}`), nil
	})
	got, err := c.Lyrics(t.Context(), track)
	if err != nil || calls != 1 || got.TrackURI != track.URI || got.Source != "lrclib" || len(got.Lines) != 1 {
		t.Fatalf("lyrics %+v err=%v calls=%d", got, err, calls)
	}
}

func TestInvalidTrackURI(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected request")
		return nil, music.ErrLyricsInvalid
	})
	for _, uri := range []string{"", "alt:track:one\x00", "alt:track:one two", "alt:track:one\n", "alt:track:one\x7f", "alt:track:\xff", strings.Repeat("x", 513)} {
		track := fixture()
		track.URI = uri
		if _, err := c.Lyrics(t.Context(), track); !errors.Is(err, music.ErrLyricsInvalid) {
			t.Fatalf("URI %q: %v", uri, err)
		}
	}
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("secret body token") }
func (failingBody) Close() error             { return nil }

func TestRetryableFailuresAndDeadline(t *testing.T) {
	for _, c := range []*lrclib.LRCLIB{
		client(func(*http.Request) (*http.Response, error) { return nil, errors.New("secret URL token") }),
		client(func(*http.Request) (*http.Response, error) {
			r := response(200, "")
			r.Body = failingBody{}
			return r, nil
		}),
	} {
		_, err := c.Lyrics(t.Context(), fixture())
		if err == nil || err.Error() != "LRCLIB request failed" || errors.Is(err, music.ErrLyricsUnavailable) || errors.Is(err, music.ErrLyricsInvalid) {
			t.Fatalf("non-context failure: %v", err)
		}
	}
	c := client(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	_, err := c.Lyrics(ctx, fixture())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
}

func TestTimedBlankBoundary(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) {
		return response(200, `{`+identity+`"syncedLyrics":"[00:00]word\n[00:01]\n[00:03]next"}`), nil
	})
	got, err := c.Lyrics(t.Context(), fixture())
	if err != nil || !got.Synced || len(got.Lines) != 3 || got.Lines[0].EndMS != 1000 || got.Lines[1].StartMS != 1000 || got.Lines[1].EndMS != 3000 || got.Lines[1].Text != "" {
		t.Fatalf("blank break: %+v %v", got, err)
	}
	if lines, err := lrclib.ParseLRC("[00:01]\n[00:02]   "); err != nil || len(lines) != 0 {
		t.Fatalf("all blank: %+v %v", lines, err)
	}
	if _, err := lrclib.ParseLRC(strings.Repeat("[00:01]\n", 2000) + "[00:02]word"); !errors.Is(err, music.ErrLyricsInvalid) {
		t.Fatalf("blank line bound: %v", err)
	}
}

func TestInputAndParserBounds(t *testing.T) {
	c := client(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected request")
		return nil, music.ErrLyricsInvalid
	})
	bad := fixture()
	bad.Artists = nil
	bad.Artist = ""
	if _, err := c.Lyrics(t.Context(), bad); !errors.Is(err, music.ErrLyricsInvalid) {
		t.Fatal(err)
	}
	for _, field := range []string{"title", "artist", "album"} {
		bad = fixture()
		switch field {
		case "title":
			bad.Title = strings.Repeat("x", 1025)
		case "artist":
			bad.Artist = strings.Repeat("x", 1025)
			bad.Artists = nil
		case "album":
			bad.Album = strings.Repeat("x", 1025)
		}
		if _, err := c.Lyrics(t.Context(), bad); !errors.Is(err, music.ErrLyricsInvalid) {
			t.Fatalf("%s: %v", field, err)
		}
	}
	if _, err := lrclib.ParseLRC(strings.Repeat("[00:01]ok\n", 2001)); !errors.Is(err, music.ErrLyricsInvalid) {
		t.Fatal(err)
	}
	lines, err := lrclib.ParseLRC("[00:00.001]A\n[offset:-5]\n[00:00.010]B")
	if err != nil || lines[0].StartMS != 0 || lines[1].StartMS != 5 {
		t.Fatalf("offset clamp: %+v %v", lines, err)
	}
}
