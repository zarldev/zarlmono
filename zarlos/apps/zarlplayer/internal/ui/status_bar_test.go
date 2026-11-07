package ui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func statusRows(d *driver) []string { return strings.Split(d.view(), "\n") }

func TestStatusBarPinnedAndTruthful(t *testing.T) {
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}} {
		service := &driverService{playback: music.Playback{Ready: true, Error: "API Failure: CaseSensitive Details", Track: music.Track{URI: "cached-track", Title: "Song CASE", Artist: "Artist CASE"}}}
		d := newDriver(t, service, ui.Options{Demo: true})
		d.pulse()
		d.resize(size[0], size[1])
		rows := statusRows(d)
		last := rows[len(rows)-1]
		if !strings.Contains(last, "API Failure: CaseSensitive") || !strings.HasSuffix(last, "0% ◇") || strings.Contains(last, "ctrl+t") {
			t.Fatalf("%v: header=%q status=%q", size, rows[0], last)
		}
		if ansi.StringWidth(last) != size[0] || strings.Contains(strings.Join(rows[:len(rows)-1], ""), "API Failure") {
			t.Fatalf("%v: status escaped bottom row", size)
		}
	}
}

func TestNarrowErrorKeepsConnectionGlyph(t *testing.T) {
	for _, tc := range []struct {
		name               string
		ready, demo, ascii bool
		glyph              string
	}{
		{"offline", false, false, false, "○"},
		{"connected", true, false, false, "●"},
		{"demo", false, true, false, "◇"},
		{"ascii", true, false, true, "*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &driverService{playback: music.Playback{Ready: tc.ready, Volume: 73, Error: strings.Repeat("error DETAIL ", 10)}}
			d := newDriver(t, service, ui.Options{Demo: tc.demo, ASCII: tc.ascii})
			d.pulse()
			for _, width := range []int{1, 5, 16, 23} {
				d.resize(width, 4)
				rows := statusRows(d)
				last := rows[len(rows)-1]
				if !strings.HasSuffix(last, tc.glyph) || ansi.StringWidth(last) != width {
					t.Fatalf("width %d lost reserved glyph: %q", width, last)
				}
				if width >= 5 && !strings.HasPrefix(last, "e") {
					t.Fatalf("width %d lost error lane: %q", width, last)
				}
			}
		})
	}
}

func TestFinalChromeAcrossSizes(t *testing.T) {
	service := &driverService{playback: music.Playback{Ready: true, Track: music.Track{URI: "track", Title: "Track CASE", Artist: "Artist CASE", DurationMS: 60000}}}
	d := newDriver(t, service, ui.Options{Demo: true})
	d.pulse()
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}} {
		d.resize(size[0], size[1])
		rows := statusRows(d)
		if !strings.Contains(rows[0], "Track CASE") || !strings.Contains(strings.Join(rows, "\n"), "0:00 / 1:00") || !strings.HasSuffix(rows[len(rows)-1], "0% ◇") {
			t.Fatalf("%v: playing chrome: %q / %q", size, rows[0], rows[len(rows)-1])
		}
		if ansi.StringWidth(rows[len(rows)-1]) != size[0] {
			t.Fatalf("%v: footer not pinned: %q", size, rows[len(rows)-1])
		}
	}
}

func TestCompactPlaybackModesAndErrorPriority(t *testing.T) {
	service := &driverService{
		library:  []music.Playlist{{ID: "playlist", Name: "Fixture"}},
		playback: music.Playback{Ready: true, Playing: true, Shuffle: true, Repeat: "context", Volume: 63, Track: music.Track{URI: "track", Title: "Song", DurationMS: 60000}},
	}
	d := newDriver(t, service, ui.Options{})
	d.pulse()
	d.resize(80, 24)
	rows := statusRows(d)
	if !strings.Contains(rows[len(rows)-1], "shuffle · repeat context") || !strings.Contains(rows[len(rows)-1], "63% ●") {
		t.Fatalf("compact playback modes or volume missing: %q", rows[len(rows)-1])
	}
	service.playback.Error = "failure sentinel"
	d.pulse()
	rows = statusRows(d)
	if !strings.Contains(rows[len(rows)-1], "failure sentinel") || strings.Contains(rows[len(rows)-1], "shuffle") || !strings.Contains(rows[0], "Song") {
		t.Fatalf("error did not take priority without removing player: %q", rows[len(rows)-1])
	}
}
