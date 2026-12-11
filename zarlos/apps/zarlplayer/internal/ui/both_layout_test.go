package ui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func bothChrome(t *testing.T, w, h int) *driver {
	t.Helper()
	lines := []music.LyricLine{{Text: "alpha"}, {Text: "beta"}, {Text: "gamma"}, {Text: "delta"}, {Text: "epsilon"}, {Text: "zeta"}, {Text: "eta"}, {Text: "theta"}}
	s := &chromeService{driverService: driverService{playback: music.Playback{Ready: true, Playing: true, Spectrum: []float64{1}, Track: music.Track{URI: "spotify:track:a", Title: "Song", Artist: "Artist", Album: "Album"}}}, lyrics: music.Lyrics{Cached: true, RefreshError: "private", Provider: "Provider", Lines: lines}}
	d := chromeDriver(t, s, true)
	d.resize(w, h)
	d.key("y")
	d.key("y")
	waitForNavigationView(t, d, "alpha")
	return d
}
func bothLine(t *testing.T, d *driver, lyric string, fullscreen bool) {
	t.Helper()
	rows := chromeRows(d)
	for _, row := range rows {
		x := strings.Index(row, lyric)
		if x < 0 {
			continue
		}
		bar := strings.Index(row, "█")
		if bar < 0 || bar <= x+len(lyric) || strings.Contains(row[:bar], "█") {
			t.Fatalf("lyrics/spectrum not horizontal: %q", row)
		}
		if fullscreen && (x >= len([]rune(row))/3 || !strings.HasSuffix(row, "█")) {
			t.Fatalf("F4 halves/right edge: %q", row)
		}
		return
	}
	t.Fatalf("missing %q in %q", lyric, rows)
}
func TestBothAudioHorizontalAndFooterless(t *testing.T) {
	d := bothChrome(t, 100, 28)
	for _, fullscreen := range []bool{false, true} {
		if fullscreen {
			d.key("f")
		}
		for _, lyric := range []string{"alpha", "beta", "gamma", "delta"} {
			bothLine(t, d, lyric, fullscreen)
		}
		rows := chromeRows(d)
		if strings.Contains(strings.Join(rows, ""), "cached") || strings.Contains(strings.Join(rows, ""), "Provider") || strings.Contains(strings.Join(rows, ""), "lyrics (unsynced)") {
			t.Fatal("obsolete lyrics footer")
		}
	}
	// Pausing is an observable provider snapshot transition, not a private field edit.
	s := &chromeService{driverService: driverService{playback: music.Playback{Ready: true, Track: music.Track{URI: "spotify:track:a", Title: "Song"}}}, lyrics: music.Lyrics{Lines: []music.LyricLine{{Text: "alpha"}}}}
	paused := chromeDriver(t, s, true)
	paused.resize(100, 28)
	paused.key("y")
	paused.key("y")
	waitForNavigationView(t, paused, "alpha")
	for _, row := range chromeRows(paused) {
		if strings.Contains(row, "alpha") && strings.Contains(row, "█") {
			t.Fatalf("paused audio row contains spectrum: %q", row)
		}
	}
}
func TestBothAudioTinyWidthAndFullLastRow(t *testing.T) {
	for _, w := range []int{1, 2, 5, 11, 12, 20, 80, 120} {
		for h := 1; h <= 12; h++ {
			// View exercises the actual bounded audio pane at each terminal size.
			s := &chromeService{driverService: driverService{playback: music.Playback{Ready: true, Playing: true, Spectrum: []float64{1}, Track: music.Track{URI: "spotify:track:a", Title: "Song"}}}, lyrics: music.Lyrics{Lines: []music.LyricLine{{Text: "one"}, {Text: "two"}, {Text: "three"}, {Text: "four"}, {Text: "five"}}}}
			d := chromeDriver(t, s, true)
			d.resize(w, h)
			d.key("y")
			d.key("y")
			d.key("f")
			rows := chromeRows(d)
			for _, row := range rows[:h] {
				if ansi.StringWidth(row) != w {
					t.Fatalf("%dx%d row %q", w, h, row)
				}
			}
			if w < 12 && strings.Contains(strings.Join(rows, ""), "█") {
				t.Fatalf("narrow lyrics priority %dx%d: %q", w, h, rows)
			}
		}
	}
}
func TestBothAudioColumns(t *testing.T) {
	for _, tc := range []struct{ w, left, right int }{{100, 49, 50}, {101, 50, 50}} {
		d := bothChrome(t, tc.w, 28)
		d.key("f")
		row := ""
		for _, line := range chromeRows(d) {
			if strings.Contains(line, "alpha") && strings.Contains(line, "█") {
				row = line
				break
			}
		}
		if row == "" || strings.Index(row, "█") != tc.left+1 || len([]rune(row))-strings.Index(row, "█") != tc.right {
			t.Fatalf("fullscreen columns %d: %q", tc.w, row)
		}
	}
}
func TestNormalBothColumnGeometry(t *testing.T) {
	for _, w := range []int{80, 100, 120} {
		d := bothChrome(t, w, 30)
		rows := chromeRows(d)
		for _, lyric := range []string{"alpha", "beta"} {
			bothLine(t, d, lyric, false)
		}
		row := ""
		for _, r := range rows {
			if strings.Contains(r, "alpha") {
				row = r
				break
			}
		}
		if !strings.Contains(row, "track:") || !strings.HasSuffix(row, "█") || strings.Index(row, "alpha") <= strings.Index(row, "track:") {
			t.Fatalf("width %d metadata/audio columns %q", w, row)
		}
	}
}
func TestFullscreenColumnBoundsAllWidths(t *testing.T) {
	for w := 1; w <= 120; w++ {
		s := &chromeService{driverService: driverService{playback: music.Playback{Ready: true, Playing: true, Spectrum: []float64{1}, Track: music.Track{URI: "spotify:track:a"}}}, lyrics: music.Lyrics{Lines: []music.LyricLine{{Text: "a"}}}}
		d := chromeDriver(t, s, true)
		d.resize(w, 28)
		d.key("y")
		d.key("y")
		d.key("f")
		for _, row := range chromeRows(d)[:28] {
			if ansi.StringWidth(row) != w {
				t.Fatalf("width %d: %q", w, row)
			}
		}
	}
}
func TestBothFullscreenUsesEveryAudioRow(t *testing.T) {
	d := bothChrome(t, 100, 10)
	d.key("f")
	rows := chromeRows(d)
	for _, lyric := range []string{"alpha", "beta", "gamma", "delta"} {
		if !strings.Contains(strings.Join(rows, "\n"), lyric) {
			t.Fatalf("missing audio row %q: %q", lyric, rows)
		}
	}
	if !strings.Contains(rows[len(rows)-2], "█") {
		t.Fatalf("last audio row unavailable: %q", rows)
	}
}
