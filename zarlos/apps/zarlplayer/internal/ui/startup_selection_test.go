package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestStartupSelectionRestoresExactVisibleOccurrenceWithoutPlayback(t *testing.T) {
	s := &flowSelectionService{selection: flowSelectionFixture(), state: music.Ready}
	d, batch := flowSelectionDriver(t, s)
	if d.model.Init() == nil {
		t.Fatal("Init did not schedule startup commands")
	}
	d.send(batch[1]())
	view := d.view()
	if s.calls != 1 || s.wrong || !strings.Contains(view, "Recent") || !strings.Contains(view, "Second") || !strings.Contains(view, "First") || strings.Contains(view, "Unavailable or unsupported playlist item") {
		t.Fatalf("startup selection not mapped: calls=%d wrong=%v view=%s", s.calls, s.wrong, view)
	}
	if !strings.Contains(view, "Second") || !strings.Contains(view, "Artist") {
		t.Fatalf("preview selected wrong track: %s", view)
	}
	selectedSecond, selectedFirst := false, false
	for _, row := range strings.Split(view, "\n") {
		if strings.HasPrefix(row, "▸") && strings.Contains(row, "Second") {
			selectedSecond = true
		}
		if strings.HasPrefix(row, "▸") && strings.Contains(row, "First") {
			selectedFirst = true
		}
	}
	if !selectedSecond || selectedFirst {
		t.Fatalf("exact saved occurrence not selected: %s", view)
	}
	if s.playback.Ready || s.playback.Playing || len(s.playback.Queue) != 0 || s.played != 0 || len(s.actions) != 0 {
		t.Fatal("restoring browsing selection changed playback")
	}
	d.send(batch[0]())
	d.has("Recent", "Second")
}

func TestStartupSelectionIgnoresNavigationAndMissingFact(t *testing.T) {
	for _, keyPress := range []string{"j", "s"} {
		s := &flowSelectionService{selection: flowSelectionFixture(), state: music.Ready}
		d, batch := flowSelectionDriver(t, s)
		d.key(keyPress)
		d.send(batch[1]())
		if strings.Contains(d.view(), "Second") {
			t.Fatalf("%q overwritten by late result", keyPress)
		}
	}
	s := &flowSelectionService{state: music.Unavailable}
	d, batch := flowSelectionDriver(t, s)
	d.send(batch[1]())
	if strings.Contains(d.view(), "Second") || strings.Contains(d.view(), "Recent") {
		t.Fatal("missing fact should be quiet")
	}
}

func TestStartupSelectionRejectsUnsupportedSelectedRowAndAccountChange(t *testing.T) {
	s := &flowSelectionService{selection: flowSelectionFixture(), state: music.Ready}
	s.playback.Account = "profile-one"
	d, batch := flowSelectionDriver(t, s)
	s.playback.Account = "profile-two"
	d.send(batch[1]())
	if strings.Contains(d.view(), "Second") {
		t.Fatal("cross-account startup selection applied")
	}
	s.playback.Account = "profile-one"
	s.selection.Index = 1
	s.selection.TrackURI = s.selection.Tracks[1].URI
	retry := d.model.Init()().(tea.BatchMsg)
	d.send(retry[1]())
	if strings.Contains(d.view(), "Second") {
		t.Fatal("unsupported saved row replaced with another track")
	}
}
