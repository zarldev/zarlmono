package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestSingleLetterViewsAndRetiredBindings(t *testing.T) {
	for _, origin := range []string{"", "art"} {
		for _, tc := range []struct{ key, marker string }{
			{"l", "playlists"}, {"q", "queue"}, {"h", "help"}, {"s", "saved search"}, {"m", "settings / actions"},
		} {
			t.Run(origin+"/"+tc.key, func(t *testing.T) {
				d := newDriver(t, &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: "one", Title: "First"}}}}}, ui.Options{})
				d.resize(90, 24)
				d.key("enter")
				if origin != "" {
					d.key("f")
				}
				if cmd := d.send(tea.KeyPressMsg{Text: tc.key}); cmd != nil {
					t.Fatalf("view %q scheduled work", tc.key)
				}
				d.has(tc.marker)
				if tc.key == "h" || tc.key == "s" || tc.key == "m" {
					d.key("esc")
					if origin == "art" {
						if !strings.Contains(d.view(), "░░░") {
							t.Fatal("panel did not restore artwork")
						}
					} else {
						d.has("First")
					}
				} else if strings.Contains(d.view(), "░░░") {
					t.Fatalf("%s retained art", tc.key)
				}
			})
		}
		d := newDriver(t, &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: "one", Title: "First"}}}}}, ui.Options{})
		d.resize(90, 24)
		d.key("enter")
		if origin != "" {
			d.key("f")
		}
		before := d.view()
		for _, retired := range []string{"A", "E", "L", "B", "S", "R", "Y", "H", "Q", "?", "o", "w", ",", ".", "0", "ctrl+l", "f1", "f4", "f5", "f6", "f7"} {
			if cmd := d.send(tea.KeyPressMsg{Text: retired}); cmd != nil || d.view() != before {
				t.Fatalf("retired %q still active in %q", retired, origin)
			}
		}
	}
}

func TestSingleLetterTextAndGlobalQuit(t *testing.T) {
	for _, panel := range []struct {
		name string
		open func(*driver)
	}{
		{"search", func(d *driver) { d.key("s") }},
		{"open", func(d *driver) {
			d.key("m")
			for range 4 {
				d.key("down")
			}
			d.key("enter")
		}},
	} {
		d := newDriver(t, &driverService{}, ui.Options{})
		d.resize(90, 24)
		panel.open(d)
		const input = "lcqsafmdhnpxretvy"
		for _, r := range input {
			if cmd := d.send(tea.KeyPressMsg{Text: string(r)}); cmd != nil {
				t.Fatalf("input %q escaped %s", r, panel.name)
			}
		}
		d.has("> " + input + "▏")
	}
	for _, origin := range []string{"", "art", "menu", "help", "search", "open", "logs"} {
		for _, quit := range []string{"ctrl+q", "ctrl+c"} {
			d := newDriver(t, &driverService{}, ui.Options{})
			d.resize(90, 24)
			switch origin {
			case "art":
				d.key("f")
			case "menu":
				d.key("m")
			case "help":
				d.key("h")
			case "search":
				d.key("s")
			case "open":
				d.key("m")
				for range 4 {
					d.key("down")
				}
				d.key("enter")
			case "logs":
				d.key("d")
			}
			cmd := d.send(tea.KeyPressMsg{Text: quit})
			if cmd == nil {
				t.Fatalf("%s missing in %s", quit, origin)
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatalf("%s did not quit %s", quit, origin)
			}
		}
	}
}

func TestMenuRendersSelectedEntryWithoutMutatingState(t *testing.T) {
	for _, size := range [][2]int{{100, 30}, {70, 24}, {30, 10}, {8, 4}} {
		d := newDriver(t, &driverService{}, ui.Options{})
		d.resize(size[0], size[1])
		d.key("m")
		d.key("end")
		before := d.view()
		if got := d.view(); got != before {
			t.Fatalf("%v: render mutated menu", size)
		}
		d.resize(100, 30)
		d.has("11/11", "Search Spotify catalog")
		if !strings.Contains(d.view(), "▸") {
			t.Fatalf("%v: last menu entry not scrolled into view", size)
		}
	}
}
