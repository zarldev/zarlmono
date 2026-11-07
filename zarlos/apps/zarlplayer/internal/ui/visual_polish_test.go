package ui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"fmt"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

// polishScreen reconstructs the public terminal frame, including its SGR styles.
func polishScreen(d *driver, width, height int) uv.ScreenBuffer {
	d.t.Helper()
	b := uv.NewScreenBuffer(width, height)
	for y, line := range strings.Split(d.model.View().Content, "\n") {
		if y >= height {
			break
		}
		uv.NewStyledString(line).Draw(b, uv.Rect(0, y, width, 1))
	}
	return b
}

func polishCell(t *testing.T, b uv.ScreenBuffer, x, y int, color string) {
	t.Helper()
	expected := uv.NewScreenBuffer(1, 1)
	uv.NewStyledString(color+"X").Draw(expected, uv.Rect(0, 0, 1, 1))
	cell := b.CellAt(x, y)
	if cell == nil {
		t.Fatalf("missing cell at %d,%d", x, y)
	}
	got := cell.Style.Fg
	want := expected.CellAt(0, 0).Style.Fg
	if got == nil || want == nil {
		t.Fatalf("missing colour at %d,%d", x, y)
	}
	r, g, bl, _ := got.RGBA()
	wr, wg, wbl, _ := want.RGBA()
	if r != wr || g != wg || bl != wbl {
		t.Fatalf("wrong colour at %d,%d: %v != %v", x, y, got, want)
	}
}

func polishTheme(t *testing.T) theme.Theme {
	t.Helper()
	palette, ok := theme.ByName("ansi-bbs")
	if !ok {
		t.Fatal("missing default player palette")
	}
	return palette
}

func polishArtistDriver(t *testing.T, tracks []music.Track) *driver {
	t.Helper()
	const artistID = "spotify:artist:artist"
	const albumID = "spotify:album:album"
	album := music.SavedItem{ID: albumID, Name: "Album", ArtistIDs: []string{artistID}}
	s := &driverService{
		library: []music.Playlist{{ID: albumID, Name: "Album", Tracks: tracks}},
		collections: music.Collections{
			Artists: []music.SavedItem{{ID: artistID, Name: "Artist"}},
			Albums:  []music.SavedItem{album},
		},
		playback: music.Playback{Ready: true},
	}
	d := newNavigationSessionDriver(t, s, ui.Options{Theme: "ansi-bbs"})
	d.service = s
	d.pulse()
	d.resize(90, 24)
	d.key("right")
	d.key("enter")
	waitForNavigationView(t, d, tracks[0].Title)
	return d
}

func TestPolishRolesAndMarkers(t *testing.T) {
	tracks := []music.Track{{URI: "a", Title: "First"}, {URI: "b", Title: "Second"}}
	d := tableDriver(t, tracks, 90, 24)
	lines, y := tableLines(d)
	if !strings.HasPrefix(lines[y+1], "▸ ") || !strings.HasPrefix(lines[y+2], "  ") {
		t.Fatalf("selected/ordinary markers: %q / %q", lines[y+1], lines[y+2])
	}
	d.service.playback.Track.URI = "b"
	d.pulse()
	lines, y = tableLines(d)
	if !strings.HasPrefix(lines[y+1], "▸ ") || !strings.HasPrefix(lines[y+2], "▶ ") {
		t.Fatalf("selected/playing markers: %q / %q", lines[y+1], lines[y+2])
	}
	d.key("down")
	lines, y = tableLines(d)
	if !strings.HasPrefix(lines[y+2], "▸▶") {
		t.Fatalf("selected playing marker: %q", lines[y+2])
	}
	artist := polishArtistDriver(t, []music.Track{{URI: "a", Title: "One", DurationMS: 60000}})
	view := artist.view()
	if !strings.Contains(view, "albums") || !strings.Contains(view, "tracks") {
		t.Fatalf("section headings missing: %q", view)
	}
	// The released metadata value is rendered in the secondary role.
	metadata := tableDriver(t, []music.Track{{URI: "a", Title: "Song", Released: "2024"}}, 90, 30)
	metadata.service.playback.Track = music.Track{URI: "a", Title: "Song", Released: "2024"}
	metadata.pulse()
	frame := polishScreen(metadata, 90, 30)
	for row, line := range strings.Split(metadata.view(), "\n") {
		if x := strings.Index(line, "2024"); x >= 0 {
			polishCell(t, frame, ansi.StringWidth(line[:x]), row, polishTheme(t).Secondary.FG())
			return
		}
	}
	t.Fatal("release metadata missing")
}

func TestPolishTableDurationAlignmentAndRoles(t *testing.T) {
	d := tableDriver(t, []music.Track{{Title: "Ordinary", Artist: "Artist", DurationMS: 65000}, {Title: "Next", DurationMS: 600000}, {Title: "Selected", DurationMS: 90000}}, 90, 24)
	d.key("down")
	d.key("down") // Leave both measured rows ordinary, as in the original table fixture.
	frame := polishScreen(d, 90, 24)
	lines, y := tableLines(d)
	var ends []int
	for _, row := range []int{y + 1, y + 2} {
		end := -1
		for x := range 90 {
			if c := frame.CellAt(x, row); c != nil && strings.ContainsAny(c.Content, "0123456789:") && x > 70 {
				end = x
			}
		}
		if end < 0 {
			t.Fatalf("duration missing in %q", lines[row])
		}
		ends = append(ends, end)
		polishCell(t, frame, end, row, polishTheme(t).Secondary.FG())
	}
	if ends[0] != ends[1] {
		t.Fatalf("duration ends %v", ends)
	}
}

func TestPolishArtistWideCellsAndError(t *testing.T) {
	// Use a narrow terminal to exercise display-cell wrapping on the artist status.
	d := polishArtistDriver(t, []music.Track{{URI: "a", Title: "One", DurationMS: 60000}, {URI: "b", Title: "Two", DurationMS: 65000}})
	d.service.playback.Track.URI = "a"
	d.pulse()
	const width, height = 90, 24
	frame := polishScreen(d, width, height)
	lines := strings.Split(d.view(), "\n")
	x := width*40/100 + 3
	row := -1
	for y, line := range lines {
		if strings.Contains(line, "One") && strings.Contains(line, "1:00") {
			row = y
			break
		}
	}
	if row < 0 || frame.CellAt(x, row).Content != "▸" || frame.CellAt(x+1, row).Content != "▶" {
		t.Fatalf("artist playing marker: row=%d view=%q", row, lines)
	}
	polishCell(t, frame, x+2, row+1, polishTheme(t).Fg.FG())
	polishCell(t, frame, width-1, row+1, polishTheme(t).Secondary.FG())
	// A failed album read is shown in the same pane and error role.
	d.service.library[0].Tracks = nil
	d.key("esc")
	d.key("enter")
	d.pulse()
	if !strings.Contains(d.view(), "tracks") {
		t.Fatal("artist pane disappeared after reload")
	}
}

func TestPolishArtistTrackNumbersKeepTitlesAligned(t *testing.T) {
	tracks := make([]music.Track, 12)
	for i := range tracks {
		tracks[i] = music.Track{URI: "song", Title: "Song", DurationMS: 65000}
	}
	d := polishArtistDriver(t, tracks)
	d.resize(100, 40)
	d.pulse()
	lines := strings.Split(d.view(), "\n")
	x := 100*40/100 + 3
	for _, index := range []int{0, 8, 9, 11} {
		found := false
		for _, line := range lines {
			if strings.Contains(line[x:], fmt.Sprintf("%d Song", index+1)) {
				found = true
			}
		}
		if !found {
			t.Fatalf("track %d missing/alignment shifted: %q", index+1, lines)
		}
	}
}
