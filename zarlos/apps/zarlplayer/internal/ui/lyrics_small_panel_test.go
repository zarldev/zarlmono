package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsTinyPanelPagingAlwaysAdvances(t *testing.T) {
	s := &lyricsPlaybackService{playback: music.Playback{Ready: true, Account: "fixture", Track: music.Track{URI: "spotify:track:0123456789012345678901"}}, document: music.Lyrics{Lines: []music.LyricLine{{Text: "one"}, {Text: "two"}, {Text: "three"}}}}
	d := newLyricsSessionDriver(t, s, 80, 6)
	d.key("y")
	waitLyricsView(t, d, "one")
	d.send(tea.KeyPressMsg{Code: uv.KeyPgDown})
	if view := d.view(); !strings.Contains(view, "two") || strings.Contains(view, "one") {
		t.Fatalf("two-row panel did not advance: %s", view)
	}
	d.send(tea.KeyPressMsg{Code: uv.KeyPgUp})
	if view := d.view(); !strings.Contains(view, "one") {
		t.Fatalf("two-row panel did not return to first line: %s", view)
	}
}
