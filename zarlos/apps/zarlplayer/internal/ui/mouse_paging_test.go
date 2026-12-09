package ui_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestMouseArtistWheelPagesWithoutMovingAlbumSelection(t *testing.T) {
	s := &fakePageService{pages: map[string]map[int]music.AlbumPage{
		"artist-one": {0: makePage("artist-one", 0, 10, 10), 10: makePage("artist-one", 10, -1, 2)},
	}}
	d := remainingPageDriver(t, s)
	d.resize(90, 18)
	d.key("enter")
	x, y := mousePoint(t, d, "▸ Release 0")
	for range 8 {
		mouseWheel(d, x, y, tea.MouseWheelDown)
	}
	if len(s.calls) != 2 || s.calls[0].offset != 0 || s.calls[1].offset != 10 {
		t.Fatalf("wheel did not use bounded artist paging: %+v", s.calls)
	}
	// The viewport moved, but Enter must still open the original selected album.
	d.key("enter")
	if len(s.opens) == 0 || s.opens[len(s.opens)-1] != "album-0" {
		t.Fatalf("artist wheel changed album selection: %v", s.opens)
	}
}
