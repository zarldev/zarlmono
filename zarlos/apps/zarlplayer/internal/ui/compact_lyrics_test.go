package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCompactLyricsKeepContextAndInputGeometry(t *testing.T) {
	for _, width := range []int{40, 80, 100, 160} {
		for _, both := range []bool{false, true} {
			t.Run(fmt.Sprintf("width=%d/both=%t", width, both), func(t *testing.T) {
				s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Playing: true, Volume: 63, PositionMS: 60000, Spectrum: []float64{1}, Track: music.Track{URI: "spotify:track:manual", Title: "Midnight Transit", Artist: "Aurora Vale", DurationMS: 231000}}, document: music.Lyrics{Synced: true, Lines: []music.LyricLine{{StartMS: 60000, Text: "city lights and quiet skies"}, {StartMS: 61000, Text: "we follow the glow"}}}}
				for i := 2; i < 30; i++ {
					s.document.Lines = append(s.document.Lines, music.LyricLine{StartMS: 60000 + int64(i)*1000, Text: fmt.Sprintf("verse %02d", i)})
				}
				d := newLyricsSessionDriver(t, s, width, 14)
				d.key("y")
				waitLyricsView(t, d, "city lights")
				if both {
					d.key("y")
				}
				view := d.view()
				parts := []string{"city lights", "we follow", "Aurora Vale", "1:00 / 3:51", "63%"}
				if width == 40 || !both {
					parts = append(parts, "Midnight Transit")
				}
				for _, part := range parts {
					if !strings.Contains(view, part) {
						t.Fatalf("width=%d both=%t missing %q: %s", width, both, part, view)
					}
				}
				if width == 40 {
					if strings.Contains(view, "track:") {
						t.Fatalf("compact metadata not compact: %s", view)
					}
				} else if !strings.Contains(view, "track:") || !strings.Contains(view, "artist:") {
					t.Fatalf("large metadata missing: %s", view)
				}
				lines := strings.Split(view, "\n")
				for _, row := range lines {
					if got := ansi.StringWidth(row); got != width {
						t.Fatalf("width=%d rendered row width=%d: %q", width, got, row)
					}
				}
				y, x := -1, -1
				for i, row := range lines {
					if col := strings.Index(row, "city lights"); col >= 0 {
						y, x = i, utf8.RuneCountInString(row[:col])
						break
					}
				}
				if y < 0 || x < 0 {
					t.Fatalf("lyrics viewport absent: %s", view)
				}
				d.send(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
				if got := d.view(); strings.Contains(got, "city lights") || !strings.Contains(got, "verse 03") {
					t.Fatalf("wheel did not enter manual scroll: %s", got)
				}
				d.key("ctrl+g")
				if got := d.view(); !strings.Contains(strings.Split(got, "\n")[y], "city lights") {
					t.Fatalf("follow did not resume: %s", got)
				}
			})
		}
	}
}
