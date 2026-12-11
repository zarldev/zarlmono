package ui_test

import (
	"strings"
	"testing"

	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func colourChrome(t *testing.T, d *driver, word string) string {
	t.Helper()
	rows := chromeRows(d)
	b := galleryScreen(d.model.View().Content, ansi.StringWidth(rows[0]), len(rows))
	var fg string
	found := false
	for y, row := range rows {
		if i := strings.LastIndex(row, word); i >= 0 {
			x := utf8.RuneCountInString(row[:i])
			c := b.CellAt(x, y)
			if c != nil && c.Style.Fg != nil {
				fg, found = galleryRGB(c.Style.Fg), true
			}
		}
	}
	if !found {
		t.Fatalf("missing styled cell %q: %s", word, d.view())
	}
	return fg
}
func tableColourChrome(t *testing.T, d *driver, word string) (string, bool) {
	t.Helper()
	rows := chromeRows(d)
	b := galleryScreen(d.model.View().Content, ansi.StringWidth(rows[0]), len(rows))
	for y, row := range rows {
		if i := strings.Index(row, word); i >= 0 && strings.Contains(row, "        ") && y > 5 && y < 20 {
			x := utf8.RuneCountInString(row[:i])
			c := b.CellAt(x, y)
			if c != nil {
				return galleryRGB(c.Style.Fg), c.Style.Attrs&uv.AttrBold != 0
			}
		}
	}
	t.Fatalf("missing table cell %q: %s", word, d.view())
	return "", false
}
func TestSemanticRowAndStatusColours(t *testing.T) {
	s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "List", Tracks: []music.Track{{URI: "spotify:track:playing", Title: "Playing"}, {URI: "spotify:track:selected", Title: "Selected"}, {URI: "spotify:track:ordinary", Title: "Ordinary"}}}}, playback: music.Playback{Ready: true, Playing: true, Track: music.Track{URI: "spotify:track:playing", Title: "Playing"}}}}
	d := chromeDriver(t, s, false)
	d.resize(100, 30)
	d.key("enter")
	playing, _ := tableColourChrome(t, d, "Playing")
	ordinary, _ := tableColourChrome(t, d, "Ordinary")
	if playing == "" || playing != ordinary || !strings.Contains(chromeRows(d)[10], "▸▶") {
		t.Fatalf("selected playing row %q vs %q: %q", playing, ordinary, chromeRows(d)[10])
	}
	d.key("down")
	playing, bold := tableColourChrome(t, d, "Playing")
	if playing == ordinary || !bold {
		t.Fatalf("unselected playing row %q ordinary %q bold=%t", playing, ordinary, bold)
	}
	selected, _ := tableColourChrome(t, d, "Selected")
	if selected != ordinary {
		t.Fatalf("selected foreground %q vs ordinary %q", selected, ordinary)
	}
	if !strings.Contains(d.view(), "▸ 2") && !strings.Contains(d.view(), "▸▶2") {
		t.Fatalf("selection marker missing: %s", d.view())
	}
	s.playback.Error = "audio disconnected"
	d.pulse()
	errorColor := colourChrome(t, d, "audio disconnected")
	if errorColor == "" || errorColor == ordinary {
		t.Fatal("playback error must have signal colour")
	}
}
func TestSemanticTableAndPreviewCells(t *testing.T) {
	s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "List", Tracks: []music.Track{{URI: "spotify:track:playing", Title: "Playing", Artist: "Artist"}, {URI: "spotify:track:selected", Title: "Selected", Artist: "Artist: Subtitle"}, {URI: "spotify:track:ordinary", Title: "Other"}}}}, playback: music.Playback{Ready: true, Playing: true, Track: music.Track{URI: "spotify:track:playing", Title: "Playing"}}}}
	d := chromeDriver(t, s, false)
	d.resize(100, 30)
	d.key("enter")
	d.key("down")
	green, _ := tableColourChrome(t, d, "Playing")
	fg, _ := tableColourChrome(t, d, "Selected")
	other, _ := tableColourChrome(t, d, "Other")
	if green == fg || fg != other {
		t.Fatalf("row colours playing=%s selected=%s other=%s", green, fg, other)
	}
	label := colourChrome(t, d, "artist:")
	value := colourChrome(t, d, "Artist: Subtitle")
	if label == value || !strings.Contains(d.view(), "Artist: Subtitle") {
		t.Fatal("preview label/value hierarchy or artist colon lost")
	}
}

func TestSemanticHomeAndArtistPlayingCells(t *testing.T) {
	s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:album:one", Name: "Album", Tracks: []music.Track{{URI: "spotify:track:artist-song", Title: "Playing title", DurationMS: 60000}, {URI: "spotify:track:other", Title: "Ordinary title"}}}}, playback: music.Playback{Ready: true, Playing: true, Track: music.Track{URI: "spotify:track:artist-song", Title: "Playing title"}}, collections: music.Collections{Artists: []music.SavedItem{{ID: "a", Name: "Selected Artist"}, {ID: "b", Name: "Ordinary Artist"}}, Albums: []music.SavedItem{{ID: "spotify:album:one", Name: "Album", ArtistIDs: []string{"b"}}}}}}
	d := chromeDriver(t, s, true)
	d.resize(90, 20)
	d.key("tab")
	selected := colourChrome(t, d, "Selected Artist")
	ordinary := colourChrome(t, d, "Ordinary Artist")
	if selected == ordinary { // Home selection uses a background highlight rather than signal foreground.
		rows := chromeRows(d)
		b := galleryScreen(d.model.View().Content, 90, 20)
		var selectedBG, ordinaryBG string
		for y, row := range rows {
			for _, item := range []struct {
				word string
				out  *string
			}{{"Selected Artist", &selectedBG}, {"Ordinary Artist", &ordinaryBG}} {
				if i := strings.Index(row, item.word); i >= 0 {
					*item.out = galleryRGB(b.CellAt(utf8.RuneCountInString(row[:i]), y).Style.Bg)
				}
			}
		}
		if selectedBG == ordinaryBG {
			t.Fatalf("home selection not distinct fg=%q bg=%q", selected, selectedBG)
		}
	}
	d.key("enter")
	waitForNavigationView(t, d, "Ordinary title")
	playing := colourChrome(t, d, "Playing title")
	other := colourChrome(t, d, "Ordinary title")
	rows := chromeRows(d)
	b := galleryScreen(d.model.View().Content, 90, 20)
	var playingBG, otherBG string
	marked := false
	for y, row := range rows {
		for _, item := range []struct {
			word string
			out  *string
		}{{"Playing title", &playingBG}, {"Ordinary title", &otherBG}} {
			if i := strings.Index(row, item.word); i >= 0 && y > 9 {
				x := utf8.RuneCountInString(row[:i])
				*item.out = galleryRGB(b.CellAt(x, y).Style.Bg)
				if item.word == "Playing title" {
					marked = strings.Contains(row, "▸▶1")
				}
			}
		}
	}
	if !marked || playingBG == "" || playingBG == otherBG {
		t.Fatalf("artist playing highlight not distinguished: fg=%q/%q bg=%q/%q rows=%q", playing, other, playingBG, otherBG, rows)
	}
}
func TestSemanticPreviewDurationIsSecondary(t *testing.T) {
	s := &chromeService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "List", Tracks: []music.Track{{URI: "spotify:track:song", Title: "Title", Artist: "Artist", DurationMS: 65000}}}}}}
	d := chromeDriver(t, s, false)
	d.resize(80, 24)
	d.key("enter")
	duration := colourChrome(t, d, "1:05")
	title := colourChrome(t, d, "Title")
	if duration == "" || duration == title {
		t.Fatalf("duration not secondary: %s vs %s rows=%q", duration, title, chromeRows(d))
	}
}
func TestFullscreenMetadataBackdropIsBounded(t *testing.T) {
	s := &chromeService{driverService: driverService{playback: music.Playback{Ready: true, Track: music.Track{URI: "spotify:track:song", Title: "Title", Artist: "Artist", Album: "Album", Label: "Label", Released: "2024"}}}}
	d := chromeDriver(t, s, false)
	d.resize(100, 30)
	d.key("f")
	rows := chromeRows(d)
	b := galleryScreen(d.model.View().Content, 100, 30)
	for y, row := range rows {
		if i := strings.LastIndex(row, "Label"); i >= 0 {
			x := utf8.RuneCountInString(row[:i])
			if x < 2 || b.CellAt(x-1, y) == nil || b.CellAt(x-2, y) == nil {
				t.Fatalf("invalid label position %d,%d row=%q", x, y, row)
			}
			if b.CellAt(x-1, y).Style.Bg == nil || b.CellAt(x-2, y).Style.Bg != nil {
				t.Fatalf("label backdrop unbounded at %d,%d", x, y)
			}
			return
		}
	}
	t.Fatal("fullscreen label missing")
}
