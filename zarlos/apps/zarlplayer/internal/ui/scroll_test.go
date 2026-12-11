package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// The viewport contract is observed through the actual playlist page, rather
// than calling the private scrolling calculation with unrepresentable cursors.
func TestListStartLookaheadAndBounds(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		total, selected, visible int
		want                     int
	}{
		{"first", 100, 0, 10, 0},
		{"before-scroll", 100, 6, 10, 0},
		{"fourth-last", 100, 7, 10, 1},
		{"middle", 100, 50, 10, 44},
		{"near-end", 100, 98, 10, 90},
		{"last", 100, 99, 10, 90},
		{"short-list", 3, 2, 10, 0},
		{"small-viewport", 100, 50, 4, 48},
		{"single-row", 100, 50, 1, 50},
		{"no-rows", 100, 50, 0, 0},
		{"empty-list", 0, 0, 10, 0},
		{"negative-selection", 100, -5, 10, 0},
		{"oversized-selection", 100, 200, 10, 90},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ui.ViewportStart(tc.total, tc.selected, tc.visible); got != tc.want {
				t.Fatalf("ViewportStart(%d, %d, %d) = %d, want %d", tc.total, tc.selected, tc.visible, got, tc.want)
			}
		})
	}
	for visible := 1; visible <= 25; visible++ {
		for selected := range 100 {
			start := ui.ViewportStart(100, selected, visible)
			if start < 0 || start > max(0, 100-visible) || selected < start || selected >= start+visible {
				t.Fatalf("selection %d outside viewport [%d,%d) at height %d", selected, start, start+visible, visible)
			}
		}
	}
}

func scrollingPlaylist(t *testing.T) *driver {
	t.Helper()
	tracks := make([]music.Track, 80)
	for i := range tracks {
		tracks[i] = music.Track{URI: fmt.Sprintf("spotify:track:%022d", i), Title: fmt.Sprintf("Track %03d", i)}
	}
	f := &driverService{library: []music.Playlist{{ID: "spotify:playlist:scroll", Name: "Scroll fixture", Tracks: tracks}}}
	d := newDriver(t, f, ui.Options{})
	// The six-row header, page title, playlist caption, table heading and
	// two footer rows leave height-12 rows for playlist entries.
	d.resize(40, 10+12)
	d.key("enter")
	d.key("v")
	for range 20 {
		d.key("j")
	}
	return d
}

func TestTrackTableShowsUpcomingRows(t *testing.T) {
	d := scrollingPlaylist(t)
	lines := strings.Split(d.view(), "\n")
	selectedRow := -1
	for i, line := range lines {
		if strings.Contains(line, "Track 020") {
			selectedRow = i
			break
		}
	}
	if selectedRow < 0 || !strings.Contains(lines[selectedRow], "▸ ") {
		t.Fatalf("selected track not marked: %q", d.view())
	}
	for offset := 1; offset <= 3; offset++ {
		if selectedRow+offset >= len(lines) || !strings.Contains(lines[selectedRow+offset], fmt.Sprintf("Track %03d", 20+offset)) {
			t.Fatalf("upcoming track %d missing beneath selected row: %q", 20+offset, d.view())
		}
	}
}
