package ui_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type fallbackSourceError struct{ err error }

func (e fallbackSourceError) Error() string {
	return "secret-like provider message must not be rendered"
}
func (e fallbackSourceError) Unwrap() error        { return e.err }
func (e fallbackSourceError) LyricsSource() string { return "lrclib" }

func TestLyricsErrorsIdentifyActualSourceWithoutRawErrorText(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fallbackSourceError{music.ErrLyricsUnavailable}, "lyrics unavailable on LRCLIB"},
		{fallbackSourceError{music.LyricsHTTPError{Status: 429}}, "LRCLIB lyrics unavailable (HTTP 429)"},
		{errors.Join(errors.New("wrapped private detail"), fallbackSourceError{&music.LyricsHTTPError{Status: 503}}), "LRCLIB lyrics unavailable (HTTP 503)"},
		{music.LyricsHTTPError{Status: 403}, "Spotify lyrics unavailable (HTTP 403)"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			s := &retrievalUIService{driverService: driverService{playback: music.Playback{Ready: true, Playing: true, Account: "account", Track: music.Track{URI: "spotify:track:a", Title: "Source test"}}}}
			s.set(music.TRACK, "spotify:track:a", music.Result{})
			s.mu.Lock()
			s.snapshots[music.TRACK]["spotify:track:a"] = retrievalSnapshot{err: tc.err}
			s.mu.Unlock()
			d := publicSession(t, s)
			d.key("y")
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				d.pulse()
				if strings.Contains(d.view(), tc.want) {
					break
				}
			}
			d.has(tc.want)
			if strings.Contains(d.view(), "secret-like") || strings.Contains(d.view(), "wrapped private") {
				t.Fatal("provider details leaked")
			}
			if strings.Contains(tc.want, "503") {
				lines := strings.Split(d.view(), "\n")
				if strings.Contains(strings.Join(lines[:len(lines)-1], "\n"), "503") || !strings.Contains(lines[len(lines)-1], "503") {
					t.Fatalf("typed 503 must be confined to bottom status: %q", d.view())
				}
			}
		})
	}
}
