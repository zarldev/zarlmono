package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func tableDriver(t *testing.T, tracks []music.Track, width, height int) *driver {
	t.Helper()
	s := &driverService{library: []music.Playlist{{ID: "playlist", Name: "Fixture", Tracks: tracks}}}
	d := newDriver(t, s, ui.Options{})
	d.resize(width, height)
	d.key("enter")
	return d
}

func tableLines(d *driver) ([]string, int) {
	d.t.Helper()
	lines := strings.Split(strings.ReplaceAll(d.view(), "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.Contains(line, "title") && strings.Contains(line, "#") {
			return lines, i
		}
	}
	d.t.Fatalf("track heading missing: %q", lines)
	return nil, 0
}

func TestTrackTableColumnsAndValues(t *testing.T) {
	added := time.Now().Add(-3 * time.Hour)
	tracks := []music.Track{
		{Title: "Mixed CASE title", Artist: "Artist NAME", Album: "Album Name", DurationMS: 205000, AddedAt: added},
		{Title: "Unknown", DurationMS: -1},
	}
	d := tableDriver(t, tracks, 100, 24)
	lines, y := tableLines(d)
	positions := []int{}
	for _, column := range []string{"#", "title", "artist", "album", "added", "duration"} {
		p := strings.Index(lines[y], column)
		if p < 0 || len(positions) > 0 && p <= positions[len(positions)-1] {
			t.Fatalf("missing/out of order %q in %q", column, lines[y])
		}
		positions = append(positions, p)
	}
	for _, value := range []string{"▸ ", "1", "Mixed CASE title", "Artist NAME", "Album Name", "3h ago", "3:25"} {
		if !strings.Contains(lines[y+1], value) {
			t.Fatalf("missing %q in %q", value, lines[y+1])
		}
	}
	if !tracks[0].AddedAt.Equal(added) {
		t.Fatal("render changed original AddedAt")
	}
	if !strings.Contains(lines[y+2], "Unknown") || strings.Count(lines[y+2], "—") != 2 {
		t.Fatalf("unknown metadata: %q", lines[y+2])
	}
	for _, line := range lines[len(lines)-2:] {
		if strings.Contains(line, "Mixed CASE title") || strings.Contains(line, "Unknown") {
			t.Fatal("reserved bottom rows overwritten")
		}
	}
}

func TestTrackTableResponsiveAndSanitized(t *testing.T) {
	tracks := []music.Track{{Title: "Wide 界界界 👩‍🚀\x1b[31m RED\x1b[0m\nsecond", Artist: "A\tB", Album: "Album"}}
	d := tableDriver(t, tracks, 80, 24)
	for _, tc := range []struct {
		width        int
		want, absent []string
	}{
		{80, []string{"#", "title", "artist", "album", "duration"}, []string{"added"}},
		{60, []string{"title", "artist", "duration"}, []string{"added", "album"}},
		{38, []string{"#", "title", "duration"}, []string{"artist", "album", "added"}},
	} {
		d.resize(tc.width, 24)
		lines, y := tableLines(d)
		for _, col := range tc.want {
			if !strings.Contains(lines[y], col) {
				t.Errorf("width %d: missing %q in %q", tc.width, col, lines[y])
			}
		}
		for _, col := range tc.absent {
			if strings.Contains(lines[y], col) {
				t.Errorf("width %d: unexpected %q in %q", tc.width, col, lines[y])
			}
		}
		if strings.Contains(lines[y+1], "\x1b") || strings.Contains(lines[y+1], "\n") || strings.Contains(lines[y+1], "[31m") {
			t.Errorf("control sequence leaked: %q", lines[y+1])
		}
	}
	for w := 1; w <= 120; w++ {
		for h := 1; h < 10; h++ {
			for _, rows := range [][]music.Track{tracks, {{Title: "Dated", AddedAt: time.Now()}, {Title: "Undated"}}} {
				fixture := tableDriver(t, rows, w, h)
				for _, line := range strings.Split(fixture.view(), "\n") {
					if ansi.StringWidth(line) > w {
						t.Fatalf("%dx%d: row exceeds width: %q", w, h, line)
					}
				}
			}
		}
	}
}

func TestTrackTableBalancedMetadata(t *testing.T) {
	added := time.Now().Add(-3 * time.Hour)
	tracks := []music.Track{
		{Title: "A long enough track title", Artist: "Artist name longer than twelve", Album: "Album name longer than twelve", AddedAt: added},
		{Title: "Unknown date", Artist: "Another artist", Album: "Another album"},
	}
	for _, tc := range []struct {
		width                   int
		withDates, wantDate     bool
		titleWidth              int
		artistWidth, albumWidth int
	}{
		{80, false, false, 15, 21, 22},
		{80, true, false, 15, 21, 22},
		{89, true, true, 15, 22, 22},
		{100, false, false, 30, 24, 24},
		{100, true, true, 19, 24, 24},
	} {
		rows := append([]music.Track(nil), tracks...)
		if !tc.withDates {
			rows[0].AddedAt = time.Time{}
		}
		d := tableDriver(t, rows, tc.width, 24)
		lines, y := tableLines(d)
		if strings.Contains(lines[y], "added") != tc.wantDate {
			t.Errorf("width %d dates %t: heading %q", tc.width, tc.withDates, lines[y])
		}
		// Adjacent heading offsets expose the exact allocated cell widths.
		heading := lines[y]
		for _, col := range []struct {
			name, next string
			want       int
		}{
			{"title", "artist", tc.titleWidth},
			{"artist", "album", tc.artistWidth},
			{"album", "duration", tc.albumWidth},
		} {
			if col.name == "album" && tc.wantDate {
				col.next = "added"
			}
			start, end := strings.Index(heading, col.name), strings.Index(heading, col.next)
			if start < 0 || end < 0 || end-start-1 != col.want {
				t.Errorf("width %d dates %t: %s width got %d, want %d in %q", tc.width, tc.withDates, col.name, end-start-1, col.want, heading)
			}
		}
		for _, value := range []string{"Artist name longer th", "Album name longer than", "A long enough t"} {
			if !strings.Contains(lines[y+1], value) {
				t.Errorf("width %d dates %t: missing %q in %q", tc.width, tc.withDates, value, lines[y+1])
			}
		}
		if tc.wantDate && (!strings.Contains(lines[y+1], "3h ago") || !strings.Contains(lines[y+2], "—")) {
			t.Errorf("mixed dates not displayed: %q / %q", lines[y+1], lines[y+2])
		}
	}
}

func TestTrackTableScrollKeepsOriginalNumbersAndDuplicates(t *testing.T) {
	tracks := make([]music.Track, 100)
	for i := range tracks {
		tracks[i].Title = fmt.Sprintf("Visible row %03d", i+1)
		tracks[i].Artist = "Same"
	}
	d := tableDriver(t, tracks, 80, 24)
	for range 98 {
		d.key("down")
	}
	lines, y := tableLines(d)
	selected := -1
	for i := y + 1; i < len(lines)-2 && !strings.HasPrefix(lines[i], "────"); i++ {
		if strings.Contains(lines[i], "Visible row 099") {
			selected = i
			if !strings.Contains(lines[i], "▸ ") || !strings.Contains(lines[i], "99") {
				t.Fatalf("selected row not visible: %q", lines[i])
			}
		}
	}
	if selected < 0 || !strings.Contains(lines[selected-2], "97") || !strings.Contains(lines[selected-2], "Visible row 097") {
		t.Fatalf("scrolled index lost: selected=%d rows=%q", selected, lines)
	}
	if !strings.Contains(lines[selected+1], "Visible row 100") || strings.Contains(strings.Join(lines[len(lines)-2:], ""), "Visible row") {
		t.Fatal("final page did not fill available viewport or painted beyond status area")
	}
}
