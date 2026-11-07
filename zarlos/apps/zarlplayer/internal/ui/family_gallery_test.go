package ui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func TestFamilyHeaderGallery(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	palette := os.Getenv("ZARL_FAMILY_GALLERY_THEME")
	if palette != "" {
		if _, ok := theme.ByName(palette); !ok {
			t.Fatalf("unknown gallery theme %q", palette)
		}
	}
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}} {
		f := &driverService{library: []music.Playlist{{ID: "fixture", Name: "evening selections"}}}
		d := newDriver(t, f, ui.Options{Demo: true, Theme: palette})
		d.resize(size[0], size[1])
		canvas := galleryScreen(d.model.View().Content, size[0], size[1])
		lines := strings.Split(ansi.Strip(canvas.Render()), "\n")
		if size[0] == 160 {
			// The family logo occupies its own band; the first body heading
			// starts immediately after its divider, not inside the logo.
			headingY := -1
			for y, line := range lines {
				if strings.Contains(line, "playlists") {
					headingY = y
					break
				}
			}
			if headingY != 12 || !strings.Contains(strings.Join(lines[:headingY], "\n"), `/\\`) || lines[headingY-1] != strings.Repeat("─", size[0]) {
				t.Fatalf("body heading not directly after the 12-row family logo band: row=%d", headingY)
			}
		}
		if directory := os.Getenv("ZARLPLAYER_UI_GALLERY"); directory != "" {
			if err := os.MkdirAll(directory, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(directory, fmt.Sprintf("family-idle-%dx%d.html", size[0], size[1]))
			if err := os.WriteFile(path, []byte(galleryHTML(canvas, size[0], size[1], "family idle header")), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
