package ui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/chrome"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func TestThemePickerAndInputSafety(t *testing.T) {
	palettes := theme.Builtins()
	if len(palettes) < 2 {
		t.Fatal("theme catalogue requires at least two palettes")
	}
	d := newDriver(t, &driverService{}, ui.Options{Theme: palettes[0].Name})
	original := d.model.View().Content
	d.key("ctrl+t")
	d.has("theme")
	d.key("down")
	d.has(palettes[1].Name)
	d.key("esc")
	if d.model.View().Content != original {
		t.Fatal("picker cancellation did not restore appearance")
	}
	d.key("s")
	search := d.model.View().Content
	d.key("ctrl+t")
	d.has("search")
	if d.model.View().Content != search {
		t.Fatal("theme picker replaced search editor")
	}
}

func TestChromeGeometryAndPlain(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, ascii := range []bool{false, true} {
		d := newDriver(t, &driverService{}, ui.Options{ASCII: ascii})
		for _, size := range [][2]int{{1, 3}, {20, 9}, {40, 14}, {80, 24}, {160, 45}} {
			palette, _ := theme.ByName("ansi-bbs")
			style := chrome.Style{Theme: palette, ASCII: ascii, Plain: true}
			for _, line := range []string{style.Rule("library", size[0], true), style.Strip("status", "ctrl+t theme", size[0])} {
				if ansi.StringWidth(line) != size[0] || strings.Contains(line, "\x1b[") {
					t.Fatalf("plain chrome size %v ascii=%v: width %d", size, ascii, ansi.StringWidth(line))
				}
			}
			d.resize(size[0], size[1])
			lines := strings.Split(strings.TrimSuffix(d.model.View().Content, "\n"), "\n")
			if len(lines) != size[1] {
				t.Fatalf("size %v: %d rows", size, len(lines))
			}
			for _, line := range lines {
				if size[0] > 1 && ansi.StringWidth(ansi.Strip(line)) != size[0] {
					t.Fatalf("size %v ascii=%v: width %d", size, ascii, ansi.StringWidth(ansi.Strip(line)))
				}
			}
		}
	}
}

func TestContentChromeChangesWithFocusAndPlayback(t *testing.T) {
	idle := newDriver(t, &driverService{}, ui.Options{})
	idle.has("zarlamp", "playlists")
	if strings.Contains(idle.view(), "▓") {
		t.Fatal("synthetic spectrum in idle view")
	}
	playing := newDriver(t, &driverService{playback: music.Playback{Track: music.Track{Title: "a song", URI: "track:one"}}}, ui.Options{})
	playing.key("space")
	playing.has("track:    a song", "playlists")
}
