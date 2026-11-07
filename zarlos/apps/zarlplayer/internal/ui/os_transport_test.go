package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestNextPreviousControlPlayerNotSelection(t *testing.T) {
	for _, overlay := range []string{"", "art"} {
		t.Run("overlay="+overlay, func(t *testing.T) {
			f := &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: "spotify:track:selected", Title: "Selected"}, {URI: "spotify:track:other", Title: "Other"}}}}, playback: music.Playback{Ready: true, Track: music.Track{URI: "spotify:track:playing", Title: "Playing"}, PositionMS: 9000}}
			d := newDriver(t, f, ui.Options{})
			d.key("enter")
			d.key("j")
			if overlay == "art" {
				d.key("f")
			}
			before := d.view()
			for i, k := range []string{"n", "p"} {
				d.key(k)
				if len(f.actions) != i+1 || f.actions[i].Kind != []string{"next", "previous"}[i] {
					t.Fatalf("%q actions=%+v", k, f.actions)
				}
				if f.playback.Track.URI != "spotify:track:playing" || f.playback.PositionMS != 9000 || d.view() != before {
					t.Fatalf("%q changed playback or view in %q", k, overlay)
				}
			}
		})
	}
}

func TestTransportKeysRemainEditorText(t *testing.T) {
	for _, overlay := range []string{"search", "open", "pass"} {
		f := &driverService{}
		d := newDriver(t, f, ui.Options{})
		switch overlay {
		case "search":
			d.key("s")
		case "open":
			d.key("m")
			for range 4 {
				d.key("down")
			}
			d.key("enter")
		case "pass":
			d.key("m")
			d.key("enter")
		}
		d.key("n")
		d.key("p")
		want := "np"
		if overlay == "pass" {
			want = "••"
		}
		if !strings.Contains(d.view(), want) || len(f.actions) != 0 {
			t.Fatalf("%s: input lost or sent transport: %s", overlay, d.view())
		}
	}
}

func TestHelpDescribesOSMediaControls(t *testing.T) {
	d := newDriver(t, &driverService{}, ui.Options{})
	d.resize(160, 50)
	d.key("h")
	help := d.view()
	if !strings.Contains(help, "help") || !strings.Contains(help, "navigation") || strings.Contains(help, "N play next") {
		t.Fatalf("initial transport help: %s", help)
	}
	seen := help
	for i := 0; i < 60 && (!strings.Contains(seen, "n next track · p previous track") || !strings.Contains(seen, "e enqueue selected track") || !strings.Contains(seen, "m settings/actions")); i++ {
		d.key("j")
		seen += "\n" + d.view()
	}
	if !strings.Contains(seen, "n next track · p previous track") || !strings.Contains(seen, "e enqueue selected track") || !strings.Contains(seen, "m settings/actions") || strings.Contains(seen, "N play next") {
		t.Fatalf("transport help while scrolling: %s", seen)
	}
}
