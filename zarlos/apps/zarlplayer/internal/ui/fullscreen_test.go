package ui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func fullscreenRows(t *testing.T, size [2]int, playback music.Playback) ([]string, string) {
	t.Helper()
	s := &layoutAudioService{driverService: driverService{
		library:  []music.Playlist{{ID: "playlist", Name: "Fixture"}},
		playback: playback,
	}}
	d := newLayoutAudioDriver(t, s)
	d.key("f")
	d.resize(size[0], size[1])
	raw := d.model.View().Content
	return strings.Split(ansi.Strip(raw), "\n"), raw
}

func TestFullscreenGeometryAndMetadata(t *testing.T) {
	for _, size := range [][2]int{{40, 24}, {80, 24}, {100, 24}, {100, 30}} {
		state := music.Playback{Ready: true, Playing: true, Volume: 55, PositionMS: 30000, Spectrum: []float64{1}, Track: music.Track{URI: "spotify:track:real", Title: "Song", Artist: "Artist", Album: "Album", Label: "Label", Released: "2024", DurationMS: 60000}}
		lines, _ := fullscreenRows(t, size, state)
		if len(lines) != size[1] {
			t.Fatalf("%dx%d rows %d", size[0], size[1], len(lines))
		}
		for row, line := range lines {
			if ansi.StringWidth(line) != size[0] {
				t.Errorf("%dx%d row %d width %d", size[0], size[1], row, ansi.StringWidth(line))
			}
		}
		if !strings.Contains(lines[0], "0:30 / 1:00") || !strings.Contains(lines[0], "▶") || !strings.Contains(lines[1], "─") || !strings.Contains(lines[2], "Artist - Album - Song") {
			t.Fatalf("top progress/divider/caption: %q", lines[:3])
		}
		if strings.Contains(strings.Join(lines, "\n"), "label:") || strings.Contains(strings.Join(lines, "\n"), "released:") || strings.Contains(strings.Join(lines, "\n"), "track:") {
			t.Fatal("field labels in fullscreen")
		}
		if strings.Contains(lines[0], "55%") || !strings.HasSuffix(lines[size[1]-1], "55% ●") {
			t.Fatalf("footer volume: %q", lines[size[1]-1])
		}
		metadataY := size[1] - 10
		if size == [2]int{100, 30} {
			metadataY = 20
		}
		if !strings.Contains(lines[metadataY], "Label") || !strings.Contains(lines[metadataY+1], "2024") {
			t.Fatalf("metadata geometry: %q", lines)
		}
		for row := metadataY + 2; row < size[1]-1; row++ {
			if !strings.Contains(lines[row], "█") {
				t.Fatalf("spectrum row %d missing: %q", row, lines[row])
			}
		}
		state.Spectrum = nil
		blank, _ := fullscreenRows(t, size, state)
		if lines[size[1]-1] != blank[size[1]-1] {
			t.Fatal("spectrum overdraws footer")
		}
	}
}

func TestFullscreenSilentSpectrumLeavesSpaceBlank(t *testing.T) {
	for _, size := range [][2]int{{40, 24}, {100, 30}} {
		rows, _ := fullscreenRows(t, size, music.Playback{Volume: 55, Spectrum: []float64{0}})
		for row := 4; row < size[1]-1; row++ {
			if strings.ContainsAny(rows[row], "▁▂▃▄▅▆▇█") {
				t.Fatalf("%dx%d silent spectrum row %d: %q", size[0], size[1], row, rows[row])
			}
		}
		if strings.Contains(rows[0], "55%") || !strings.Contains(rows[size[1]-1], "55%") {
			t.Fatal("silent spectrum lost single footer volume")
		}
	}
}

func TestFullscreenCaptionStylesAndSanitization(t *testing.T) {
	state := music.Playback{Track: music.Track{URI: "spotify:track:real", Artist: "\x1b[31m東京\x1b[0m\nArtist", Album: "Album", Title: "Song", Label: "Label", Released: "2024"}}
	rows, raw := fullscreenRows(t, [2]int{80, 24}, state)
	if strings.Contains(raw, "\x1b[31m") || !strings.Contains(rows[2], "東京 Artist - Album - Song") {
		t.Fatalf("unsafe or missing caption: %q", raw)
	}
	if !strings.Contains(raw, ";1m") {
		t.Fatal("caption should be bold")
	}
	state.Track = music.Track{}
	empty, _ := fullscreenRows(t, [2]int{80, 24}, state)
	// The progress bar has an independent unknown-duration dash. The caption
	// and artwork metadata rows must never synthesize unknown track fields.
	metadata := strings.Join(empty[2:len(empty)-1], "\n")
	if strings.Contains(metadata, "Artist - Album - Song") || strings.Contains(metadata, "—") {
		t.Fatal("unknown fullscreen metadata must not use fake values")
	}
}

func TestFullscreenLongUnicodeCaptionBounded(t *testing.T) {
	for _, width := range []int{1, 7, 40, 80, 100} {
		rows, _ := fullscreenRows(t, [2]int{width, 24}, music.Playback{Track: music.Track{URI: "real", Artist: strings.Repeat("東京🌙", 80), Album: "Album", Title: "Song"}})
		if len(rows) != 24 {
			t.Fatalf("width %d rows %d", width, len(rows))
		}
		for i, line := range rows {
			if ansi.StringWidth(line) != width {
				t.Errorf("width %d row %d cells %d", width, i, ansi.StringWidth(line))
			}
		}
	}
}

func TestFullscreenShortTerminalKeepsTopAndVolume(t *testing.T) {
	for _, h := range []int{1, 2, 3, 4, 5, 7, 8} {
		rows, _ := fullscreenRows(t, [2]int{24, h}, music.Playback{Volume: 55, Track: music.Track{URI: "real", Artist: "Artist", Title: "Song", Label: "Label", Released: "2024"}})
		if len(rows) != h || strings.Contains(rows[h-1], "♪") {
			t.Fatalf("height %d rows: %q", h, rows)
		}
		if h > 1 && !strings.Contains(rows[h-1], "55%") {
			t.Fatalf("height %d footer: %q", h, rows)
		}
		if h > 3 && !strings.Contains(rows[2], "Artist - Song") {
			t.Fatalf("height %d caption: %q", h, rows)
		}
		if h == 2 || h == 3 {
			// The public frame prioritizes compact identity and footer at this height.
			if !strings.Contains(rows[0], "zarlamp") || strings.Contains(rows[0], "0:00") {
				t.Fatalf("height %d compact header: %q", h, rows)
			}
		} else if h > 3 && !strings.Contains(rows[0], "0:00") {
			t.Fatalf("height %d progress: %q", h, rows)
		}
	}
}
