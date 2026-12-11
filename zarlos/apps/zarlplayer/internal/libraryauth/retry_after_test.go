package libraryauth_test

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
)

func TestHTTPStatusRetryAfterMetadata(t *testing.T) {
	future := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	latest := time.Unix(0, math.MaxInt64)
	for _, tc := range []struct {
		name, header string
		present      bool
		want         time.Duration
		date         time.Time
		saturated    bool
	}{
		{name: "seconds", header: "120", present: true, want: 120 * time.Second},
		{name: "two days", header: "172800", present: true, want: 48 * time.Hour},
		{name: "week", header: "604800", present: true, want: 7 * 24 * time.Hour},
		{name: "month", header: "2592000", present: true, want: 30 * 24 * time.Hour},
		{name: "spaces", header: "  120  ", present: true, want: 120 * time.Second},
		{name: "zero", header: "0", present: true},
		{name: "many leading zeroes", header: strings.Repeat("0", 100) + "120", present: true, want: 120 * time.Second},
		{name: "huge", header: "999999999999999999999999999999999999999999999999999999", present: true, saturated: true},
		{name: "http date", header: future.Format(http.TimeFormat), present: true, date: future},
		{name: "past date", header: past.Format(http.TimeFormat), present: true, date: past},
		{name: "far future date", header: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat), present: true, saturated: true},
		{name: "negative", header: "-1"},
		{name: "plus", header: "+1"},
		{name: "fraction", header: "1.5"},
		{name: "garbage", header: "private-secret"},
		{name: "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &admissionStore{raw: admissionGrant(time.Now().Add(time.Hour))}
			c := admissionClient(t, store, func(*http.Request) (*http.Response, error) {
				r := admissionResponse(429, "private body")
				if tc.header != "" {
					r.Header.Set("Retry-After", tc.header)
				}
				return r, nil
			})
			before := time.Now()
			_, err := c.DiscoverSaved(t.Context(), "user", "albums")
			var h *libraryauth.HTTPError
			if !errors.As(err, &h) {
				t.Fatalf("status error = %v", err)
			}
			after := time.Now()
			if h.Status != 429 || h.RetryAfterPresent != tc.present || h.FromCooldown || h.Operation != "saved albums" || h.Error() != "HTTP 429" {
				t.Fatalf("metadata: %+v", h)
			}
			if !tc.present {
				if h.RetryAfter != 0 || !h.RetryAt.IsZero() {
					t.Fatalf("invalid retry timing: %+v", h)
				}
				return
			}
			if tc.saturated {
				if !h.RetryAt.Equal(latest) || h.RetryAfter < 200*365*24*time.Hour {
					t.Fatalf("saturation: %+v", h)
				}
				return
			}
			if !tc.date.IsZero() {
				if !h.RetryAt.Equal(tc.date) || (tc.date.Before(before) && h.RetryAfter != 0) || (tc.date.After(after) && (h.RetryAfter < tc.date.Sub(after) || h.RetryAfter > tc.date.Sub(before))) {
					t.Fatalf("date timing: %+v; expected %v", h, tc.date)
				}
				return
			}
			if h.RetryAfter != tc.want || h.RetryAt.Before(before.Add(tc.want)) || h.RetryAt.After(after.Add(tc.want)) {
				t.Fatalf("delta timing: %+v; expected %v", h, tc.want)
			}
		})
	}
	store := &admissionStore{raw: admissionGrant(time.Now().Add(time.Hour))}
	c := admissionClient(t, store, func(*http.Request) (*http.Response, error) {
		r := admissionResponse(503, "private body")
		r.Header.Set("Retry-After", "120")
		return r, nil
	})
	_, err := c.DiscoverSaved(t.Context(), "user", "albums")
	var h *libraryauth.HTTPError
	if !errors.As(err, &h) {
		t.Fatalf("status error = %v", err)
	}
	if h.Status != 503 || h.RetryAfterPresent || h.RetryAfter != 0 || !h.RetryAt.IsZero() {
		t.Fatalf("non-429 timing: %+v", h)
	}
}

func TestHTTPErrorSafeOperation(t *testing.T) {
	const secret = "private-query-and-token"
	for _, tc := range []struct {
		name, want string
		read       func(*libraryauth.Client) error
	}{
		{"artist albums", "artist albums", func(c *libraryauth.Client) error {
			_, err := c.DiscoverArtistAlbumPage(t.Context(), "user", "spotify:artist:0123456789ABCDEFGHIJKL", 0)
			return err
		}},
		{"saved albums", "saved albums", func(c *libraryauth.Client) error {
			_, err := c.DiscoverSaved(t.Context(), "user", "albums")
			return err
		}},
		{"followed artists", "followed artists", func(c *libraryauth.Client) error {
			_, err := c.DiscoverSaved(t.Context(), "user", "artists")
			return err
		}},
		{"account profile", "account profile", func(c *libraryauth.Client) error {
			_, err := c.DiscoverSaved(t.Context(), "user", "albums")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expiry := time.Now().Add(time.Hour)
			if tc.name == "account profile" {
				expiry = time.Now().Add(-time.Minute)
			}
			store := &admissionStore{raw: admissionGrant(expiry)}
			c := admissionClient(t, store, func(r *http.Request) (*http.Response, error) {
				if tc.name == "account profile" && r.URL.Path == "/api/token" {
					return admissionResponse(200, `{"access_token":"rotated-access","refresh_token":"rotated-refresh","token_type":"Bearer","expires_in":3600,"scope":"user-library-read user-follow-read"}`), nil
				}
				resp := admissionResponse(429, "private body "+secret)
				resp.Header.Set("Retry-After", " 172800 ")
				return resp, nil
			})
			err := tc.read(c)
			var h *libraryauth.HTTPError
			if !errors.As(err, &h) || h.Operation != tc.want || h.RetryAfter != 48*time.Hour || !h.RetryAfterPresent || h.RetryAt.IsZero() || h.FromCooldown || h.Error() != "HTTP 429" || strings.Contains(err.Error(), secret) || strings.Contains(h.Operation, secret) {
				t.Fatalf("operation %q: %v", tc.name, err)
			}
		})
	}
	store := &admissionStore{}
	c := admissionClient(t, store, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/token" {
			t.Errorf("unexpected token request: %s", r.URL)
		}
		if err := r.ParseForm(); err != nil || r.PostForm.Get("code") != secret {
			t.Errorf("authorization code not exchanged: %v", err)
		}
		resp := admissionResponse(429, "private body "+secret)
		resp.Header.Set("Retry-After", "172800")
		return resp, nil
	})
	err := c.Authorize(t.Context(), "user", func(raw string) {
		u, parseErr := url.Parse(raw)
		if parseErr != nil {
			t.Error(parseErr)
			return
		}
		callback := u.Query().Get("redirect_uri")
		q := url.Values{"state": {u.Query().Get("state")}, "code": {secret}}
		resp, requestErr := http.Get(callback + "?" + q.Encode())
		if requestErr != nil {
			t.Error(requestErr)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("callback status: %d", resp.StatusCode)
		}
	})
	var h *libraryauth.HTTPError
	if !errors.As(err, &h) || h.Operation != "library token" || h.Error() != "HTTP 429" || !h.RetryAfterPresent || strings.Contains(err.Error(), secret) {
		t.Fatalf("token operation: %v", err)
	}
}
