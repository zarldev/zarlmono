package ui_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestSavedLibraryCallbackErrorFeedback(t *testing.T) {
	const secret = "secret-code-state-token-https://example.invalid/callback"
	for _, tc := range []struct {
		name   string
		err    error
		status string
	}{
		{"denied", fmt.Errorf("%s: %w", secret, libraryauth.ErrAuthorizationDenied), "Spotify authorization was denied; playback is unchanged"},
		{"required", fmt.Errorf("%s: %w", secret, libraryauth.ErrOAuthRequired), "saved library authorization required; use m → Authorize saved library"},
		{"account mismatch", fmt.Errorf("%s: %w", secret, libraryauth.ErrAccountMismatch), "Spotify account mismatch; playback is unchanged"},
		{"keyring", fmt.Errorf("%s: %w", secret, libraryauth.ErrKeyringUnavailable), "saved library keyring unavailable"},
		{"config", fmt.Errorf("%s: %w", secret, libraryauth.ErrConfig), "saved library authorization configuration invalid"},
		{"unknown callback", errors.New("invalid callback: " + secret), "library authorization failed (check callback or network)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &callbackService{driverService: driverService{playback: music.Playback{Ready: true}, library: []music.Playlist{{ID: "cached", Name: "Cached collection"}}}, entered: make(chan struct{}, 1), finish: make(chan error, 1), url: "https://accounts.spotify.com/authorize?scope=user-library-read&redirect_uri=http%3A%2F%2F127.0.0.1%3A8989%2Flibrary%2Foauth%2Fcallback&code_challenge=" + strings.Repeat("a", 80)}
			d := menuSessionDriver(t, f, ui.Options{})
			selectMenu(t, d, 1)
			d.has("spotify library authorization", "Enter to authorize")
			d.key("enter")
			select {
			case <-f.entered:
			case <-time.After(2 * time.Second):
				t.Fatal("authorizer not called")
			}
			waitAuthView(t, d, "copy URL into browser manually")
			f.finish <- tc.err
			waitAuthView(t, d, tc.status)
			d.has("Cached collection")
			if !f.playback.Ready || strings.Contains(d.view(), secret) {
				t.Fatal("callback exposed secret or changed playback")
			}
			select {
			case <-f.entered:
				t.Fatal("callback retried authorization")
			default:
			}
		})
	}
}
