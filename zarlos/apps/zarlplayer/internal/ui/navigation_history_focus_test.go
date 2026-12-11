package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestPreviousPageArtistSongFocusDoesNotInterceptBackspace(t *testing.T) {
	f := &driverService{
		library:     []music.Playlist{{ID: "spotify:album:one", Name: "Album", Tracks: []music.Track{{URI: "spotify:track:song", Title: "Artist song"}}}},
		collections: music.Collections{Artists: []music.SavedItem{{ID: "spotify:artist:one", Name: "Artist"}}, Albums: []music.SavedItem{{ID: "spotify:album:one", Name: "Album", ArtistIDs: []string{"spotify:artist:one"}}}, ArtistState: "ready", AlbumState: "ready"},
		playback:    music.Playback{Ready: true},
	}
	d := newNavigationSessionDriver(t, f, ui.Options{})
	d.resize(100, 25)
	d.key("tab")
	d.key("enter")
	waitForNavigationView(t, d, "Artist song")
	d.has("Artist", "Album", "Artist song")
	d.key("tab")
	d.key("e")
	if len(f.actions) == 0 || f.actions[len(f.actions)-1].Track.URI != "spotify:track:song" {
		t.Fatalf("song pane was not focused: %+v", f.actions)
	}
	d.key("backspace")
	d.has("playlists", "artists", "albums")
	if strings.Contains(d.view(), "Artist song") {
		t.Fatalf("Backspace failed to leave artist song pane: %s", d.view())
	}
}

func TestPreviousPagePanelsAndEditorIsolation(t *testing.T) {
	for _, panel := range []struct{ name, key, marker string }{
		{"art", "f", "0:00 / —"}, {"help", "h", "help"}, {"menu", "m", "settings / actions"},
	} {
		t.Run(panel.name, func(t *testing.T) {
			d, f := historyDriver(t)
			d.key("q")
			d.key("backspace")
			d.key(panel.key)
			d.has(panel.marker)
			d.key("backspace")
			assertLaterSelected(t, d, f)
		})
	}
	d, f := historyDriver(t)
	d.key("q")
	d.key("backspace")
	d.key("s")
	d.key("a")
	d.key("backspace")
	d.has("search · local first", "▏")
	d.key("esc")
	assertLaterSelected(t, d, f)
	d.key("q")
	d.key("d")
	d.has("logs")
	d.key("backspace")
	d.has("queued song")

	// A provider refresh problem exposes Error details through the public menu.
	d, f = historyDriver(t)
	d.key("l")
	f.library[0].RefreshError = "fixture refresh unavailable"
	d.key("enter")
	d.has("later", "fixture refresh unavailable")
	d.key("down")
	d.key("down")
	d.key("q")
	d.key("backspace")
	d.key("m")
	for range 9 {
		d.key("down")
	}
	d.key("enter")
	d.has("playlist refresh error", "fixture refresh unavailable")
	d.key("backspace")
	d.has("settings / actions")
	d.key("backspace")
	assertLaterSelected(t, d, f)
}

func TestPreviousPageLateSearchDoesNotOverwriteRestoredPage(t *testing.T) {
	d, f := historyDriver(t)
	d.key("s")
	d.key("x")
	pending := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
	if pending == nil {
		t.Fatal("no pending search")
	}
	// The local read completes before navigation, but its delivery is late.
	// A command not yet executed would now be canceled without reading storage.
	late := pending()
	d.key("q")
	d.key("backspace")
	d.send(late)
	assertLaterSelected(t, d, f)
	if len(f.searches) != 1 || f.searches[0] != "x" {
		t.Fatalf("late local search not exercised: %v", f.searches)
	}
	if strings.Contains(d.view(), "Found") {
		t.Fatalf("late search replaced restored tracks: %s", d.view())
	}
	d.key("backspace")
	d.has("playlists", "First")
	if strings.Contains(d.view(), "later") || strings.Contains(d.view(), "Found") {
		t.Fatalf("Backspace did not return to the original library: %s", d.view())
	}
}
