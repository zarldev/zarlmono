package ui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func headerDriver(t *testing.T, width, height int, playback music.Playback) (*driver, *driverService) {
	t.Helper()
	f := &driverService{playback: playback}
	d := newDriver(t, f, ui.Options{Demo: true})
	d.resize(width, height)
	d.key("space")
	return d, f
}
func headerRows(d *driver) []string { return strings.Split(strings.TrimSuffix(d.view(), "\n"), "\n") }
func findHeaderRow(t *testing.T, rows []string, text string) string {
	t.Helper()
	for _, row := range rows {
		if strings.Contains(row, text) {
			return row
		}
	}
	t.Fatalf("header row %q missing from %q", text, rows)
	return ""
}

func TestHeaderWidgetsBounded(t *testing.T) {
	playback := music.Playback{Track: music.Track{URI: "song", Title: "東京 · A Very Long Title That Must Never Wrap Beyond the Screen", Artist: "Artist", Album: "Album", DurationMS: 240000}, PositionMS: 60000, Volume: 87, Ready: true, Playing: true, Shuffle: true, Repeat: "context"}
	for _, width := range []int{1, 7, 40, 80, 120} {
		d, _ := headerDriver(t, width, 18, playback)
		rows := headerRows(d)
		if len(rows) != 18 {
			t.Fatalf("width %d: rows %d", width, len(rows))
		}
		for i, row := range rows {
			if got := ansi.StringWidth(row); width > 1 && got != width {
				t.Errorf("width %d row %d: %d cells: %q", width, i, got, row)
			}
		}
		last := rows[len(rows)-1]
		if strings.Contains(last, "♪") || strings.Contains(last, "pause/play") || (width >= 24 && !strings.Contains(last, "🔊 87%")) || !strings.HasSuffix(last, "◇") {
			t.Errorf("width %d: bottom status/indicator: %q", width, last)
		}
		if width >= 16 {
			bar := findHeaderRow(t, rows, "1:00 / 4:00")
			if strings.Contains(bar, "🔊") || strings.Contains(bar, "%") {
				t.Errorf("width %d: duplicate volume in progress: %q", width, bar)
			}
			label := "1:00 / 4:00"
			at := strings.Index(bar, label)
			if ansi.StringWidth(bar[:at]) != 4+(width-4-len(label))/2 {
				t.Errorf("width %d: time miscentered: %q", width, bar)
			}
		}
	}
}

func TestHeaderProgressUnknownAndGradient(t *testing.T) {
	d, _ := headerDriver(t, 40, 18, music.Playback{Track: music.Track{URI: "song", Title: "Unknown duration"}, PositionMS: 21000, Playing: true})
	rows := headerRows(d)
	bar := findHeaderRow(t, rows, "0:21 / —")
	if strings.Count(strings.Join(rows, "\n"), "0:21 / —") != 1 || ansi.StringWidth(bar) != 40 {
		t.Fatalf("unknown duration escaped progress row: %q", rows)
	}
	raw := d.model.View().Content
	if !strings.Contains(raw, "\x1b[") {
		t.Fatalf("gradient/progress styles absent: %q", raw)
	}
}

func TestProgressFullWidthGeometryIndependentOfVolume(t *testing.T) {
	for _, width := range []int{7, 16, 40, 80, 100} {
		d, f := headerDriver(t, width, 18, music.Playback{Playing: true, PositionMS: 30000, Track: music.Track{URI: "track", Title: "Song", DurationMS: 60000}})
		var original string
		for _, volume := range []int{0, 99, 100, -10, 120} {
			f.playback.Volume = volume
			d.key("space") // public action refreshes the service snapshot
			rows := headerRows(d)
			row := findHeaderRow(t, rows, "▶")
			if width >= 16 {
				row = findHeaderRow(t, rows, "0:30 / 1:00")
			}
			if ansi.StringWidth(row) != width || strings.Contains(row, "🔊") || (width >= 16 && !strings.HasSuffix(row, "█")) {
				t.Fatalf("width %d volume %d: progress geometry %q", width, volume, row)
			}
			if original != "" && row != original {
				t.Fatalf("width %d volume %d shifted progress: %q != %q", width, volume, row, original)
			}
			original = row
		}
	}
}

func TestHeaderMetadataStripsStyles(t *testing.T) {
	d, _ := headerDriver(t, 80, 18, music.Playback{Track: music.Track{URI: "song", Title: "\x1b[31mHello\x1b[0m\nWorld"}, Playing: true})
	result := d.model.View().Content
	if strings.Contains(result, "\x1b[31m") || !strings.Contains(ansi.Strip(result), "Hello World") {
		t.Fatalf("metadata injection/missing: %q", result)
	}
	if !strings.Contains(result, ";1m") {
		t.Fatalf("title not bold: %q", result)
	}
}

func TestHeaderMetadataAndSpectrumGeometry(t *testing.T) {
	playback := music.Playback{Playing: true, Spectrum: []float64{1}, Track: music.Track{URI: "song", Title: "Song", Artist: "Artist", Album: "Album", Label: "Real Label", Released: "2024-01-02"}}
	d, f := headerDriver(t, 120, 27, playback)
	rows := headerRows(d)
	for row, want := range []string{"track:    Song", "artist:   Artist", "album:    Album", "label:    Real Label", "released: 2024-01-02"} {
		if !strings.Contains(rows[row], want) {
			t.Errorf("metadata row %d missing %q: %q", row, want, rows[row])
		}
	}
	if !strings.HasSuffix(rows[10], "█") {
		t.Errorf("spectrum misses right edge: %q", rows[10])
	}
	d.resize(40, 18)
	if !strings.Contains(headerRows(d)[4], "released:") {
		t.Fatalf("narrow metadata overwritten: %q", headerRows(d)[4])
	}
	d.resize(120, 27)
	f.playback.Track.Label, f.playback.Track.Released = "", ""
	d.key("space")
	rows = headerRows(d)
	if !strings.Contains(rows[3], "label:    —") || !strings.Contains(rows[4], "released: —") {
		t.Errorf("unknown metadata placeholders: %q %q", rows[3], rows[4])
	}
}
