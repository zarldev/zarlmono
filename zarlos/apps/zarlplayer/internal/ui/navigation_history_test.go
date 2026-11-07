package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func historyDriver(t *testing.T) (*driver, *driverService) {
	t.Helper()
	f := &driverService{
		library:  []music.Playlist{{ID: "spotify:playlist:first", Name: "First", Tracks: []music.Track{{URI: "one", Title: "first"}, {URI: "repeat", Title: "earlier"}, {URI: "repeat", Title: "later"}}}},
		playback: music.Playback{Ready: true, Queue: []music.Track{{URI: "queued", Title: "queued song"}}},
	}
	d := newDriver(t, f, ui.Options{})
	d.resize(90, 20)
	d.key("space")
	d.key("enter")
	d.key("down")
	d.key("down")
	return d, f
}

func assertLaterSelected(t *testing.T, d *driver, f *driverService) {
	t.Helper()
	d.has("First", "later")
	d.key("e")
	if len(f.actions) == 0 || f.actions[len(f.actions)-1].Kind != "enqueue" || f.actions[len(f.actions)-1].Track.Title != "later" || f.actions[len(f.actions)-1].Track.URI != "repeat" {
		t.Fatalf("restored wrong duplicate occurrence: %+v", f.actions)
	}
}

func TestPreviousPageQueueLibraryMultiHopAndOccurrence(t *testing.T) {
	d, f := historyDriver(t)
	d.key("q")
	d.key("down")
	d.key("q")
	d.has("queued song")
	d.key("l")
	d.key("backspace")
	d.has("queued song")
	d.key("backspace")
	assertLaterSelected(t, d, f)
	d.key("backspace")
	d.has("playlists", "First") // initial library origin
	d.key("backspace")
	d.has("playlists", "First") // empty history at root
	d.key("enter")
	d.key("down")
	d.key("down")
	d.key("l")
	d.key("l")
	d.key("backspace")
	assertLaterSelected(t, d, f)
	if len(f.opens) != 2 || f.opens[0] != "spotify:playlist:first" || f.opens[1] != "spotify:playlist:first" {
		t.Fatalf("unexpected provider navigation: %v", f.opens)
	}
}

func TestPreviousPageDistinctSearchContextsAndSnapshotIsolation(t *testing.T) {
	d, f := historyDriver(t)
	d.key("q")
	// Mutating the provider's original track data after navigation must not mutate
	// the history snapshot taken from the displayed playlist.
	f.library[0].Tracks[2].Title = "changed after route"
	d.key("backspace")
	assertLaterSelected(t, d, f)
	d.key("s")
	for _, c := range "later" {
		d.key(string(c))
	}
	d.key("enter")
	if len(f.searches) != 1 || f.searches[0] != "later" {
		t.Fatalf("search dispatch: %v", f.searches)
	}
	d.has("Found")
	d.key("q")
	d.key("backspace")
	d.has("Found")
	d.key("e")
	if got := f.actions[len(f.actions)-1].Track.Title; got != "Found" {
		t.Fatalf("search snapshot selection: %q", got)
	}
	d.key("backspace")
	assertLaterSelected(t, d, f)
}

func TestPreviousPageBoundedAndAccountPrivate(t *testing.T) {
	d, f := historyDriver(t)
	f.playback.Account = "first-account"
	d.key("space") // refresh the public playback snapshot
	for range 39 {
		d.key("q")
		d.key("l")
	}
	d.key("backspace")
	d.has("queued song") // bounded history retains the latest Queue origin
	for range 39 {
		d.key("backspace")
	}
	if strings.Contains(d.view(), "later") {
		t.Fatalf("bounded history unexpectedly retained the oldest track origin: %s", d.view())
	}
	boundedRoot := d.view()
	d.key("backspace")
	if got := d.view(); got != boundedRoot {
		t.Fatalf("history continued beyond its bounded root: before=%q after=%q", boundedRoot, got)
	}
	d.key("l")
	f.playback.Account = "second-account"
	d.key("space")
	before := d.view()
	d.key("backspace")
	if d.view() != before {
		t.Fatalf("cross-account history exposed: before=%q after=%q", before, d.view())
	}
	if !strings.Contains(d.view(), "playlists") {
		t.Fatalf("account change lost current library: %s", d.view())
	}
}
