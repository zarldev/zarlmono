package playback_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/spclient"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

const fixtureTrack = "spotify:track:0123456789012345678901"

func fetchFixtureLyrics(t *testing.T, body string) (music.Lyrics, error) {
	t.Helper()
	sp := lyricsFixture(t, playlistTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}))
	return playback.FetchLyricsFrom(t.Context(), sp, fixtureTrack)
}

func lyricsFixture(t *testing.T, transport playlistTransport) *spclient.Spclient {
	t.Helper()
	sp, err := spclient.NewSpclient(t.Context(), &librespot.NullLogger{}, &http.Client{Transport: transport},
		func(context.Context) string { return "offline.invalid:443" },
		func(context.Context, bool) (string, error) { return "offline-fixture", nil }, "fixture-device", "fixture-client")
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

func TestParseLyrics(t *testing.T) {
	valid := `{"lyrics":{"syncType":"LINE_SYNCED","language":"ja","provider":"fallback","providerDisplayName":"Spotify","lines":[{"startTimeMs":"0","endTimeMs":"0","words":"♪"},{"startTimeMs":"1000","words":"Café 東京"},{"startTimeMs":"2000","endTimeMs":"2100","words":""}]}}`
	got, err := fetchFixtureLyrics(t, valid)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Synced || got.TrackURI != fixtureTrack || got.Language != "ja" || got.Provider != "Spotify" || len(got.Lines) != 3 || got.Lines[1].StartMS != 1000 || got.Lines[1].EndMS != 0 || got.Lines[1].Text != "Café 東京" || got.Lines[2].Text != "" {
		t.Fatalf("unexpected lyrics: %+v", got)
	}
	unsynced := `{"lyrics":{"syncType":"UNSYNCED","provider":"native","lines":[{"startTimeMs":"900","endTimeMs":"1000","words":"First"}]}}`
	got, err = fetchFixtureLyrics(t, unsynced)
	if err != nil || got.Synced || got.Provider != "native" || got.Lines[0].StartMS != 0 || got.Lines[0].EndMS != 0 {
		t.Fatalf("unsynced: %+v, %v", got, err)
	}
	for _, tc := range []struct {
		name, body string
		want       error
	}{
		{"missing lyrics", `{}`, music.ErrLyricsUnavailable},
		{"null lyrics", `{"lyrics":null}`, music.ErrLyricsUnavailable},
		{"empty lines", `{"lyrics":{"syncType":"LINE_SYNCED","lines":[]}}`, music.ErrLyricsUnavailable},
		{"blank", `{"lyrics":{"syncType":"UNSYNCED","lines":[{"words":" "}]}}`, music.ErrLyricsUnavailable},
		{"unknown sync", `{"lyrics":{"syncType":"WORD_SYNCED","lines":[{"words":"hi"}]}}`, music.ErrLyricsInvalid},
		{"missing sync", `{"lyrics":{"lines":[{"words":"hi"}]}}`, music.ErrLyricsInvalid},
		{"negative", `{"lyrics":{"syncType":"LINE_SYNCED","lines":[{"startTimeMs":"-1","words":"hi"}]}}`, music.ErrLyricsInvalid},
		{"nonnumeric", `{"lyrics":{"syncType":"LINE_SYNCED","lines":[{"startTimeMs":"x","words":"hi"}]}}`, music.ErrLyricsInvalid},
		{"missing start", `{"lyrics":{"syncType":"LINE_SYNCED","lines":[{"words":"hi"}]}}`, music.ErrLyricsInvalid},
		{"backwards", `{"lyrics":{"syncType":"LINE_SYNCED","lines":[{"startTimeMs":"20","words":"a"},{"startTimeMs":"10","words":"b"}]}}`, music.ErrLyricsInvalid},
		{"end before start", `{"lyrics":{"syncType":"LINE_SYNCED","lines":[{"startTimeMs":"20","endTimeMs":"10","words":"hi"}]}}`, music.ErrLyricsInvalid},
		{"control", `{"lyrics":{"syncType":"UNSYNCED","lines":[{"words":"a\u001bb"}]}}`, music.ErrLyricsInvalid},
		{"long line", `{"lyrics":{"syncType":"UNSYNCED","lines":[{"words":"` + strings.Repeat("a", 8193) + `"}]}}`, music.ErrLyricsInvalid},
		{"too many lines", `{"lyrics":{"syncType":"UNSYNCED","lines":[` + strings.Repeat(`{"words":"a"},`, 2000) + `{"words":"a"}]}}`, music.ErrLyricsInvalid},
		{"trailing JSON", valid + `{}`, music.ErrLyricsInvalid},
		{"bad schema", `{"lyrics":{"syncType":42}}`, music.ErrLyricsInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := fetchFixtureLyrics(t, tc.body)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestFetchLyricsContract(t *testing.T) {
	calls := 0
	sp := lyricsFixture(t, playlistTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.URL.Path != "/color-lyrics/v2/track/0123456789012345678901" || r.URL.RawQuery != "" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected request: %s %s %q", r.Method, r.URL.Path, r.Header.Get("Accept"))
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("missing deadline")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"lyrics":{"syncType":"UNSYNCED","lines":[{"words":"Hello"}]}}`)), Request: r}, nil
	}))
	got, err := playback.FetchLyricsFrom(t.Context(), sp, fixtureTrack)
	if err != nil || len(got.Lines) != 1 || calls != 1 {
		t.Fatalf("lyrics %+v, err %v, calls %d", got, err, calls)
	}
	for _, uri := range []string{"spotify:episode:0123456789012345678901", "spotify:track:012345678901234567890/", "spotify:track:short"} {
		_, err := playback.FetchLyricsFrom(t.Context(), sp, uri)
		if !errors.Is(err, music.ErrLyricsUnsupported) || calls != 1 {
			t.Fatalf("invalid URI %q: %v, calls %d", uri, err, calls)
		}
	}
}

func TestFetchLyricsStatusLimitsAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		retry  string
		want   error
	}{
		{"missing", 404, "secret", "", music.ErrLyricsUnavailable},
		{"no content", 204, "", "", music.ErrLyricsUnavailable},
		{"unauthorized", 403, "secret", "", music.LyricsHTTPError{Status: 403}},
		{"rate limited", 429, "secret", "999999", music.LyricsHTTPError{Status: 429}},
		{"oversize", 200, strings.Repeat("a", (2<<20)+1), "", music.ErrLyricsInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp := lyricsFixture(t, playlistTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {tc.retry}}, Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
			}))
			_, err := playback.FetchLyricsFrom(t.Context(), sp, fixtureTrack)
			if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "offline.invalid") {
				t.Fatalf("unredacted or missing error: %v", err)
			}
			var httpErr music.LyricsHTTPError
			if errors.As(tc.want, &httpErr) {
				if !errors.As(err, &httpErr) || httpErr.Status != tc.status {
					t.Fatalf("status error: %v", err)
				}
				if tc.status == 429 && httpErr.RetryAfter != 24*time.Hour {
					t.Fatalf("retry after: %v", httpErr.RetryAfter)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	// Retry-After HTTP dates are capped through the same provider response path.
	sp := lyricsFixture(t, playlistTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {time.Now().Add(48 * time.Hour).UTC().Format(http.TimeFormat)}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}))
	_, err := playback.FetchLyricsFrom(t.Context(), sp, fixtureTrack)
	var rateErr music.LyricsHTTPError
	if !errors.As(err, &rateErr) || rateErr.RetryAfter != 24*time.Hour {
		t.Error("date retry cap")
	}
	sp = lyricsFixture(t, playlistTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"invalid"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	}))
	_, err = playback.FetchLyricsFrom(t.Context(), sp, fixtureTrack)
	if !errors.As(err, &rateErr) || rateErr.RetryAfter != 0 {
		t.Error("invalid retry")
	}
}

func TestLyricsDisconnectedAndCanceled(t *testing.T) {
	e := playback.New("")
	_, err := e.Lyrics(t.Context(), fixtureTrack)
	if err == nil || err.Error() != "player not connected" {
		t.Fatalf("disconnected: %v", err)
	}
	_, err = e.Lyrics(t.Context(), "spotify:episode:0123456789012345678901")
	if !errors.Is(err, music.ErrLyricsUnsupported) {
		t.Fatalf("episode: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = e.Lyrics(ctx, fixtureTrack)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	sp := lyricsFixture(t, playlistTransport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("token=secret") }))
	_, err = playback.FetchLyricsFrom(t.Context(), sp, fixtureTrack)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("transport error leaked: %v", err)
	}
}
