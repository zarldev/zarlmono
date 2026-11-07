package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestMediaKeysBrowseAndArtParity(t *testing.T) {
	for _, overlay := range []string{"", "art"} {
		t.Run("overlay="+overlay, func(t *testing.T) {
			f := &driverService{playback: music.Playback{Ready: true, PositionMS: 9000, Volume: 40}}
			d := newDriver(t, f, ui.Options{})
			d.resize(90, 24)
			d.key("space") // refresh playback snapshot
			f.actions = nil
			if overlay != "" {
				d.key("f")
			}
			for _, tc := range []struct {
				key, kind string
				value     int64
			}{
				{"space", "toggle", 0}, {"[", "seek", 4000}, {"]", "seek", 14000},
				{"+", "volume", 45}, {"=", "volume", 45}, {"-", "volume", 35},
				{"x", "shuffle", 0}, {"r", "repeat", 0},
			} {
				d.key(tc.key)
				if len(f.actions) == 0 {
					t.Fatalf("missing action for %q", tc.key)
				}
				a := f.actions[len(f.actions)-1]
				if a.Kind != tc.kind || a.Value != tc.value {
					t.Fatalf("%q: %+v", tc.key, a)
				}
			}
			d.key("y")
			if len(f.actions) != 8 {
				t.Fatalf("lyrics toggle dispatched media action: %+v", f.actions)
			}
			for _, key := range []string{"pgup", "pgdown"} {
				d.key(key)
				if overlay == "art" && !strings.Contains(d.view(), "░░░") {
					t.Fatalf("%q closed artwork", key)
				}
			}
			d.key("m")
			for range 5 {
				d.key("down")
			}
			d.has("Lyrics source")
			d.key("enter")
			d.has("settings / actions", "unavailable")
		})
	}
}

func TestHelpAliasReturnAndNavigationFromArt(t *testing.T) {
	for _, closeKey := range []string{"enter", "esc"} {
		t.Run(closeKey, func(t *testing.T) {
			d := newDriver(t, &driverService{}, ui.Options{})
			d.resize(90, 24)
			d.key("f")
			d.key("h")
			d.has("help")
			d.key(closeKey)
			if !strings.Contains(d.view(), "░░░") {
				t.Fatal("help did not return to artwork")
			}
			d.key("f")
			if strings.Contains(d.view(), "░░░") {
				t.Fatal("help did not return to browser")
			}
		})
	}
	for _, tc := range []struct{ key, marker string }{{"q", "queue"}, {"l", "playlists"}} {
		d := newDriver(t, &driverService{}, ui.Options{})
		d.resize(90, 24)
		d.key("f")
		d.key(tc.key)
		d.has(tc.marker)
		if strings.Contains(d.view(), "░░░") {
			t.Fatalf("%q retained artwork", tc.key)
		}
	}
	f := &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: "one", Title: "First"}}}}}
	d := newDriver(t, f, ui.Options{})
	d.resize(90, 24)
	d.key("enter")
	d.key("f")
	for _, key := range []string{"e", "a"} {
		if cmd := d.send(tea.KeyPressMsg{Text: key}); cmd != nil {
			t.Fatalf("art %q dispatched selection action", key)
		}
	}
	if len(f.actions) != 0 {
		t.Fatalf("art dispatched hidden actions: %+v", f.actions)
	}
	if !strings.Contains(d.view(), "░░░") {
		t.Fatal("hidden selection keys closed artwork")
	}
	d.key("esc")
	d.key("h")
	d.key("esc")
	d.has("First")
	if strings.Contains(d.view(), "░░░") || strings.Contains(d.view(), "navigation") {
		t.Fatal("help return state not cleared")
	}
	if cmd := d.send(tea.KeyPressMsg{Text: "ctrl+q"}); cmd == nil {
		t.Fatal("main ctrl+q did not quit")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("main ctrl+q did not yield quit")
	}
}

func TestShortcutFocusIsolation(t *testing.T) {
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
		t.Run(panel.name, func(t *testing.T) {
			f := &driverService{}
			d := newDriver(t, f, ui.Options{})
			d.resize(90, 24)
			panel.open(d)
			for _, key := range []string{"h", "f", "q", "l", "x", "r", "space", "y"} {
				if cmd := d.send(tea.KeyPressMsg{Text: key}); cmd != nil {
					t.Fatalf("%s dispatched %q behind panel", panel.name, key)
				}
			}
			if len(f.actions) != 0 {
				t.Fatalf("panel dispatched actions: %+v", f.actions)
			}
			d.has("hfqlxrspacey▏")
		})
	}
	d := newDriver(t, &driverService{}, ui.Options{})
	d.resize(90, 24)
	d.key("d")
	d.has("logs")
	for _, key := range []string{"h", "f", "q", "l", "x", "r"} {
		if cmd := d.send(tea.KeyPressMsg{Text: key}); cmd != nil {
			t.Fatalf("logs dispatched %q", key)
		}
	}
	d.has("logs")
	d.key("esc")
	if strings.Contains(d.view(), "logs") {
		t.Fatal("logs did not close")
	}
}
