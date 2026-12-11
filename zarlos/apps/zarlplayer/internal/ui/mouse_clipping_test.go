package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestMouseUnpaintedHeadingCannotChangeCatalogFocus(t *testing.T) {
	d, s := mouseFixture(t, 10, 82, 18)
	const artistID = "spotify:artist:0000000000000000000000"
	s.set(music.COLLECTION, music.CatalogSearchID, music.Result{Value: music.CatalogPage{
		Artists: []music.CatalogItem{{Ref: music.Ref{Kind: music.ARTIST, ID: artistID}, Name: "Visible Artist"}},
		Tracks:  s.tracks, Complete: true, NextOffset: -1,
	}})
	submitCatalog(d)
	d.resize(82, 10)
	// At this height the browser starts at the footer: no columns are painted.
	mouseUnchanged(t, d, tea.MouseClickMsg{X: 65, Y: 8, Button: tea.MouseLeft})
	d.resize(82, 18)
	d.key("enter")
	if len(s.plays) != 0 || len(s.requests(music.ARTIST, artistID)) == 0 {
		t.Fatalf("hidden Tracks heading stole focus: plays=%+v", s.plays)
	}
}

func TestMouseIntentSupersedesDelayedStartupSelection(t *testing.T) {
	for _, action := range []string{"click", "wheel"} {
		t.Run(action, func(t *testing.T) {
			s := &flowSelectionService{selection: flowSelectionFixture(), state: music.Ready}
			s.library = []music.Playlist{{ID: "one", Name: "Browse One"}, {ID: "two", Name: "Browse Two"}}
			d, batch := flowSelectionDriver(t, s)
			d.send(batch[0]())
			late := batch[1]()
			if action == "click" {
				mouseClickText(t, d, "Browse Two")
			} else {
				mouseWheelText(t, d, "Browse One", tea.MouseWheelDown)
			}
			d.send(late)
			if strings.Contains(d.view(), "Recent") || strings.Contains(d.view(), "Second") || s.calls != 1 || s.played != 0 {
				t.Fatalf("late startup result overrode mouse intent: calls=%d played=%d\n%s", s.calls, s.played, d.view())
			}
		})
	}
}

func TestMouseErrorPanelWheelUsesOnlyVisibleBody(t *testing.T) {
	detail := "error: " + strings.Repeat("one two three four five six seven eight nine ten ", 20) + "HTTP 503"
	d, s := failureSession(t, "ready", detail)
	d.resize(40, 18)
	d.key("right")
	d.key("right")
	retrievalMenu(d, 9)
	_, titleY := mousePoint(t, d, "saved collection error")
	bodyY := titleY + 1
	before := d.view()
	for _, point := range [][2]int{{1, titleY}, {1, 15}, {1, 16}, {1, 17}, {0, bodyY}, {39, bodyY}} {
		mouseUnchanged(t, d, tea.MouseWheelMsg{X: point[0], Y: point[1], Button: tea.MouseWheelDown})
	}
	mouseWheel(d, 1, bodyY, tea.MouseWheelDown)
	prior, after := strings.Split(before, "\n"), strings.Split(d.view(), "\n")
	if strings.TrimSpace(after[bodyY]) != strings.TrimSpace(prior[bodyY+3]) {
		t.Fatalf("error wheel did not move three body rows:\n%s", d.view())
	}
	for range 100 {
		mouseWheel(d, 1, bodyY, tea.MouseWheelDown)
	}
	last := d.view()
	mouseWheel(d, 1, bodyY, tea.MouseWheelDown)
	if d.view() != last {
		t.Fatal("error wheel did not clamp")
	}
	for range 100 {
		mouseWheel(d, 1, bodyY, tea.MouseWheelUp)
	}
	if d.view() != before || len(s.requests(music.COLLECTION, "saved")) != 1 {
		t.Fatal("error wheel changed browser/provider state or did not return to top")
	}
}
