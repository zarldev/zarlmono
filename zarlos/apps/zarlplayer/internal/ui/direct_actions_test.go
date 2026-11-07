package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestDirectTrackActions(t *testing.T) {
	for _, page := range []string{"Tracks", "Saved Search", "Queue"} {
		t.Run(page, func(t *testing.T) {
			f := &driverService{library: []music.Playlist{{ID: "spotify:playlist:weekly", Name: "Weekly", Tracks: []music.Track{{URI: "spotify:track:first", Title: "First"}, {URI: "spotify:track:selected", Title: "Selected"}}}}, playback: music.Playback{Ready: true, Queue: []music.Track{{URI: "spotify:track:first", Title: "First"}, {URI: "spotify:track:selected", Title: "Selected"}}}}
			d := newDriver(t, f, ui.Options{})
			d.resize(90, 24)
			d.key("space")
			switch page {
			case "Tracks":
				d.key("enter")
			case "Saved Search":
				d.key("enter")
				d.key("s")
				for _, r := range "selected" {
					d.key(string(r))
				}
				d.key("enter")
			case "Queue":
				d.key("q")
			}
			if page != "Saved Search" {
				d.key("down")
			}
			wantURI := "spotify:track:selected"
			if page == "Saved Search" {
				d.has("Found")
				wantURI = ""
			} else {
				d.has("Selected")
			}
			d.key("a")
			if len(f.actions) != 1 || f.actions[0].Kind != "toggle" || strings.Contains(d.view(), "settings / actions") {
				t.Fatalf("a triggered action or menu: %+v", f.actions)
			}
			d.key("e")
			if len(f.actions) != 2 || f.actions[1].Kind != "enqueue" || f.actions[1].Track.URI != wantURI {
				t.Fatalf("wrong direct enqueue from %s: %+v", page, f.actions)
			}
			d.has("enqueued")
		})
	}
}

func TestDirectActionsNoTrackAndOtherKeys(t *testing.T) {
	f := &driverService{library: []music.Playlist{{ID: "spotify:playlist:weekly", Name: "Weekly", Tracks: []music.Track{{URI: "spotify:track:selected", Title: "Selected"}}}}}
	d := newDriver(t, f, ui.Options{})
	d.resize(90, 24)
	d.key("e")
	d.has("select a track to enqueue")
	if len(f.actions) != 0 {
		t.Fatalf("no-track enqueue: %+v", f.actions)
	}
	d.key("enter")
	d.key("a")
	if strings.Contains(strings.ToLower(d.view()), "track actions") {
		t.Fatal("removed actions menu still visible")
	}
	d.key("s")
	for _, r := range "aENnp" {
		d.key(string(r))
	}
	d.has("> aENnp▏")
	if len(f.actions) != 0 {
		t.Fatalf("search dispatched actions: %+v", f.actions)
	}
	d.key("esc")
	d.key("e")
	if len(f.actions) != 1 || f.actions[0].Kind != "enqueue" || f.actions[0].Track.URI != "spotify:track:selected" {
		t.Fatalf("lowercase e did not enqueue: %+v", f.actions)
	}
	d.key("m")
	for range 3 {
		d.key("down")
	}
	d.has("Mark playlist for weekly validation")
	d.key("enter")
	if len(f.actions) != 2 || f.actions[1].Kind != "weekly" || f.actions[1].Track.URI != "spotify:playlist:weekly" {
		t.Fatalf("weekly action lost: %+v", f.actions)
	}
}
