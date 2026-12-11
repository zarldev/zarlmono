package ui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestNormalHeaderSeparatorBelowWholeSpectrum(t *testing.T) {
	for _, size := range [][2]int{{40, 20}, {80, 24}, {100, 30}, {120, 40}} {
		s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "Playlist CASE"}}, playback: music.Playback{Ready: true, Playing: true, Account: "fixture", Spectrum: []float64{1}, Track: music.Track{URI: "spotify:track:0000000000000000000001", Title: "Current CASE", Artist: "Artist", Album: "Album"}}}, lyrics: music.Lyrics{Lines: []music.LyricLine{{Text: "Actual lyric text"}}}}
		d := chromeDriver(t, s, true)
		d.resize(size[0], size[1])
		for _, lyrics := range []bool{false, true} {
			if lyrics {
				d.key("y")
			}
			rows := chromeRows(d)
			divider := -1
			for y, row := range rows {
				if strings.Contains(row, "0:00 / —") {
					divider = y
					break
				}
			}
			if divider < 1 || divider+1 >= len(rows) || !strings.Contains(rows[divider+1], "playlists") {
				t.Fatalf("%v lyrics=%t progress/browser geometry: %q", size, lyrics, rows)
			}
			if !lyrics && size[0] >= 80 && !strings.HasSuffix(rows[divider-1], "█") {
				t.Fatalf("%v spectrum last row overwritten: %q", size, rows[divider-1])
			}
			if lyrics {
				waitForNavigationView(t, d, "Actual lyric text")
			}
		}
		d.key("f")
		if strings.Contains(chromeRows(d)[2], "playlists") {
			t.Fatal("browser leaked into F4")
		}
	}
}
func TestHeaderSeparatorPreservesSmallScreenFooter(t *testing.T) {
	for h := 4; h < 18; h++ {
		for _, page := range []string{"Library", "Artist", "Tracks", "Help", "Queue", "Saved Search"} {
			s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "Playlist CASE", Tracks: []music.Track{{Title: "Track CASE"}}}}, collections: music.Collections{Artists: []music.SavedItem{{ID: "artist", Name: "Artist CASE"}}}}}
			d := chromeDriver(t, s, false)
			d.resize(40, h)
			switch page {
			case "Artist":
				d.key("tab")
				d.key("enter")
			case "Tracks":
				d.key("enter")
			case "Help":
				d.key("h")
			case "Queue":
				d.key("q")
			case "Saved Search":
				d.key("s")
				d.key("C")
				d.key("A")
				d.key("S")
				d.key("E")
				d.key("enter")
			}
			rows := chromeRows(d)
			if len(rows) < h || !strings.Contains(rows[h-1], "○") || strings.Contains(rows[h-2], "Track CASE") {
				t.Fatalf("%s height %d footer/content: %q", page, h, rows)
			}
			for _, row := range rows[:h] {
				if ansi.StringWidth(row) != 40 {
					t.Fatalf("%s height %d row %q", page, h, row)
				}
			}
		}
	}
}
