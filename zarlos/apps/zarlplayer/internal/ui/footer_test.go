package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func footerChrome(t *testing.T, s *chromeService, w, h int) *driver {
	t.Helper()
	d := chromeDriver(t, s, false)
	d.resize(w, h)
	d.key("enter")
	return d
}
func lastChrome(d *driver) string { rows := chromeRows(d); return rows[len(rows)-1] }
func TestPlaylistRefreshFooterAndTopVolume(t *testing.T) {
	s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "Playlist CASE"}}, playback: music.Playback{Ready: true, Volume: 65}}, refresh: "playlist changed during resolution"}
	d := footerChrome(t, s, 80, 24)
	for _, overlay := range []bool{false, true} {
		if overlay {
			d.key("f")
		}
		rows := chromeRows(d)
		last := rows[23]
		if !strings.Contains(last, "playlist refresh: playlist changed during resolution") || strings.Contains(last, "♪") || !strings.Contains(last, "🔊 65% ●") {
			t.Fatalf("overlay %t footer %q", overlay, last)
		}
		if strings.Contains(rows[22], "refresh") {
			t.Fatal("duplicated refresh warning")
		}
	}
}
func TestRefreshFooterBoundsAndPriority(t *testing.T) {
	s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "Playlist CASE"}}, playback: music.Playback{Ready: true, Volume: 100}}, refresh: strings.Repeat("東京 🌙\x1b[31m error\n", 50)}
	d := footerChrome(t, s, 80, 24)
	for _, w := range []int{1, 5, 6, 7, 15, 40, 80, 120} {
		d.resize(w, 24)
		last := lastChrome(d)
		if ansi.StringWidth(last) != w || strings.Contains(last, "♪") || (w < 24 && strings.Contains(last, "🔊")) || (w >= 24 && !strings.Contains(last, "🔊 100%")) || !strings.HasSuffix(last, "●") || strings.Contains(last, "……") || strings.Contains(last, "[31m") {
			t.Fatalf("width %d footer %q", w, last)
		}
	}
	// Provider playback errors supersede background refresh without private state.
	s.playback.Error = "audio output disconnected"
	d.pulse()
	if last := lastChrome(d); !strings.Contains(last, "audio output disconnected") || strings.Contains(last, "playlist refresh") {
		t.Fatalf("error priority: %q", last)
	}
	d.key("l")
	if strings.Contains(lastChrome(d), "playlist refresh") {
		t.Fatal("stale warning on library")
	}
}
func TestTracksStructuredRefreshFooterPriority(t *testing.T) {
	s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "Playlist CASE", Tracks: []music.Track{{Title: "cached"}}}}, playback: music.Playback{Ready: true}}, refresh: "refresh failed", problem: &music.Problem{Operation: "playlist", HTTPStatus: 429, RetryAt: time.Now().Add(time.Minute), FromCooldown: true}}
	d := footerChrome(t, s, 100, 28)
	if last := lastChrome(d); !strings.Contains(last, "playlist · 429 · retry") || !strings.Contains(last, "cooldown") || strings.Contains(last, "refresh failed") {
		t.Fatalf("structured footer: %q", last)
	}
	d.has("cached")
	s.playback.Error = "audio disconnected"
	d.pulse()
	if last := lastChrome(d); !strings.Contains(last, "audio disconnected") || strings.Contains(last, "playlist · 429") {
		t.Fatalf("playback priority %q", last)
	}
	s.playback.Error = ""
	d.pulse()
	d.key("l")
	if strings.Contains(lastChrome(d), "playlist refresh") {
		t.Fatal("stale playlist warning")
	}
}
