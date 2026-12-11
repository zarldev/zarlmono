package ui_test

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestMouseLibraryWheelScrollsHoveredColumnsIndependently(t *testing.T) {
	for _, width := range []int{80, 81, 82} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			d, s := mouseFixture(t, 40, width, 18)
			mouseWheelText(t, d, "Artist 00", tea.MouseWheelDown)
			mouseFirst(t, d, "Artist ", "Artist 03")
			mouseFirst(t, d, "Playlist ", "Playlist 00")
			mouseWheelText(t, d, "Album 00", tea.MouseWheelDown)
			mouseFirst(t, d, "Album ", "Album 03")
			mouseFirst(t, d, "Artist ", "Artist 03")
			d.has("▸ Playlist 00")
			before := d.model.View().Content
			for range 3 {
				if d.model.View().Content != before {
					t.Fatal("View mutated manual viewports")
				}
			}
			if len(s.plays) != 0 || len(s.actions) != 0 {
				t.Fatalf("wheel triggered playback: plays=%+v actions=%+v", s.plays, s.actions)
			}
			mouseWheelText(t, d, "Artist 03", tea.MouseWheelUp)
			mouseFirst(t, d, "Artist ", "Artist 00")
			mouseFirst(t, d, "Album ", "Album 03")
			// The viewport is not the cursor: Enter must still open Playlist 00.
			d.key("enter")
			d.has("Playlist 00", "Song 00")
			if got := s.requests(music.PLAYLIST, "spotify:playlist:mouse00"); len(got) == 0 {
				t.Fatalf("wheel changed focus/selection: %+v", got)
			}
		})
	}
}

func TestMouseLibraryClickUsesVisibleRowAndRepeatOpens(t *testing.T) {
	for _, pane := range []struct {
		name string
		kind music.Kind
		id   string
	}{
		{"Playlist", music.PLAYLIST, "spotify:playlist:mouse04"},
		{"Artist", music.ARTIST, "spotify:artist:mouse04"},
		{"Album", music.ALBUM, "spotify:album:mouse04"},
	} {
		t.Run(pane.name, func(t *testing.T) {
			d, s := mouseFixture(t, 40, 82, 18)
			mouseWheelText(t, d, pane.name+" 00", tea.MouseWheelDown)
			mouseClickText(t, d, pane.name+" 04")
			d.has("playlists", "artists", "albums", "▸ "+pane.name+" 04")
			if len(s.plays) != 0 {
				t.Fatal("first click played")
			}
			mouseClickText(t, d, pane.name+" 04")
			if got := s.requests(pane.kind, pane.id); len(got) == 0 {
				t.Fatalf("repeat click did not open visible entity %q", pane.id)
			}
			if pane.kind == music.PLAYLIST || pane.kind == music.ALBUM {
				d.has("Song 00")
			} else {
				d.has("Artist 04", "no albums returned")
			}
		})
	}
}

func TestMouseLibraryHeadingFocusAndNonContentGuards(t *testing.T) {
	d, s := mouseFixture(t, 1, 82, 25)
	_, rowY := mousePoint(t, d, "Playlist 00")
	_, headingY := mousePoint(t, d, "playlists")
	// Derive separators from the actual heading row, including remainder widths.
	heading := strings.Split(d.view(), "\n")[headingY]
	for x, r := range []rune(heading) {
		if r == '│' {
			mouseUnchanged(t, d, tea.MouseClickMsg{X: x, Y: headingY, Button: tea.MouseLeft})
		}
	}
	for _, point := range [][2]int{{0, rowY + 2}, {0, 0}, {0, 23}, {0, 24}, {-1, rowY}, {82, rowY}, {0, -1}, {0, 25}} {
		x, y := point[0], point[1]
		mouseUnchanged(t, d,
			tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
			tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	}
	x, y := mousePoint(t, d, "Album 00")
	mouseUnchanged(t, d,
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight},
		tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
	mouseClickText(t, d, "albums")
	d.has("▸ Album 00", "playlists", "artists")
	mouseClickText(t, d, "albums") // Repeating a heading click must not activate.
	if len(s.plays) != 0 || len(s.actions) != 0 {
		t.Fatal("heading or ignored mouse input played/enqueued")
	}
	d.key("enter")
	d.has("Song 00") // Heading changed focus, so Enter opens the album.
}

func TestMouseCatalogIndependentWheelAndFocusedRepeatActivation(t *testing.T) {
	d, s := mouseFixture(t, 40, 82, 18)
	submitCatalog(d)
	mouseWheelText(t, d, "Album 00", tea.MouseWheelDown)
	mouseWheelText(t, d, "Song 00", tea.MouseWheelDown)
	mouseFirst(t, d, "Album ", "Album 03")
	mouseFirst(t, d, "Song ", "Song 03")
	mouseFirst(t, d, "Artist ", "Artist 00")
	d.has("▸ Artist 00")
	mouseClickText(t, d, "Song 04")
	d.has("▸ Song 04")
	if len(s.plays) != 0 {
		t.Fatal("first track click activated")
	}
	mouseClickText(t, d, "Song 04")
	if len(s.plays) != 1 || s.plays[0].kind != music.TRACK || s.plays[0].id != "spotify:track:4" {
		t.Fatalf("repeat click playback: %+v", s.plays)
	}
}

func TestMouseClickSelectedIndexInDifferentPaneOnlyFocuses(t *testing.T) {
	d, s := mouseFixture(t, 40, 82, 18)
	submitCatalog(d)
	// Both panes initially display row zero, but only Artists has focus.
	mouseClickText(t, d, "Song 00")
	d.has("▸ Song 00")
	if len(s.plays) != 0 {
		t.Fatal("same index in a different pane activated on first click")
	}
	mouseClickText(t, d, "Song 00")
	if len(s.plays) != 1 || s.plays[0].id != "spotify:track:0" {
		t.Fatalf("focused row did not activate: %+v", s.plays)
	}
}

func TestMouseTrackTablesScrollWithoutMovingCursorAndClickPlays(t *testing.T) {
	for _, page := range []string{"tracks", "saved search", "queue"} {
		t.Run(page, func(t *testing.T) {
			d, s := mouseFixture(t, 40, 100, 18)
			switch page {
			case "tracks":
				d.key("enter")
			case "saved search":
				d.key("enter")
				d.key("s")
				d.key("S")
				d.key("enter")
			case "queue":
				d.key("q")
			}
			mouseWheelText(t, d, "Song 00", tea.MouseWheelDown)
			mouseFirst(t, d, "Song ", "Song 03")
			if len(s.actions) != 0 || len(s.plays) != 0 {
				t.Fatal("wheel activated a track")
			}
			// Enqueue is an observable check that the off-screen cursor stayed put.
			d.key("e")
			if len(s.actions) != 1 || s.actions[0].Track.URI != "spotify:track:0" {
				t.Fatalf("wheel changed selection: %+v", s.actions)
			}
			mouseClickText(t, d, "Song 04")
			d.key("e")
			if len(s.actions) != 2 || s.actions[1].Track.URI != "spotify:track:4" {
				t.Fatalf("visible row click selected wrong track: %+v", s.actions)
			}
			if len(s.plays) != 0 {
				t.Fatal("first click played")
			}
			mouseClickText(t, d, "Song 04")
			if len(s.plays) != 1 || s.plays[0].id != "spotify:track:4" {
				t.Fatalf("repeat click did not play selected track: %+v", s.plays)
			}
		})
	}
}

func TestMouseKeyboardNavigationRestoresFollowSelection(t *testing.T) {
	for _, key := range []string{"j", "k", "up", "down", "left", "right", "tab", "shift+tab", "enter"} {
		t.Run(key, func(t *testing.T) {
			d, _ := mouseFixture(t, 40, 82, 18)
			mouseWheelText(t, d, "Artist 00", tea.MouseWheelDown)
			mouseWheelText(t, d, "Album 00", tea.MouseWheelDown)
			mouseFirst(t, d, "Artist ", "Artist 03")
			if key == "shift+tab" {
				d.run(d.send(tea.KeyPressMsg{Code: uv.KeyTab, Mod: uv.ModShift}))
			} else {
				d.key(key)
			}
			if key == "enter" {
				d.key("backspace")
			}
			mouseFirst(t, d, "Artist ", "Artist 00")
			mouseFirst(t, d, "Album ", "Album 00")
		})
	}
}

func TestMouseBlockedByPanelsAndArtwork(t *testing.T) {
	for _, panel := range []string{"m", "s", "/", "ctrl+t", "d", "f"} {
		t.Run(panel, func(t *testing.T) {
			d, s := mouseFixture(t, 40, 90, 25)
			x, y := mousePoint(t, d, "Album 01")
			if panel == "ctrl+t" {
				d.send(tea.KeyPressMsg{Code: 't', Mod: uv.ModCtrl})
			} else {
				d.key(panel)
			}
			mouseUnchanged(t, d,
				tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
				tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
				tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
			if len(s.plays) != 0 || len(s.actions) != 0 {
				t.Fatal("panel mouse input reached playback")
			}
		})
	}
}

func TestMouseResizeClampEmptyAndAccountReset(t *testing.T) {
	t.Run("clamp and resize", func(t *testing.T) {
		d, _ := mouseFixture(t, 40, 82, 18)
		x, y := mousePoint(t, d, "Artist 00")
		for range 30 {
			mouseWheel(d, x, y, tea.MouseWheelDown)
		}
		d.has("Artist 39", "▸ Playlist 00")
		before := d.view()
		mouseWheel(d, x, y, tea.MouseWheelDown)
		if d.view() != before {
			t.Fatal("wheel did not clamp at end")
		}
		d.resize(83, 35)
		d.has("Artist 39")
		mouseClickText(t, d, "Artist 39")
		d.has("▸ Artist 39")
		d.resize(2, 5)
		mouseUnchanged(t, d, tea.MouseClickMsg{X: 1, Y: 2, Button: tea.MouseLeft}, tea.MouseWheelMsg{X: 1, Y: 2, Button: tea.MouseWheelDown})
	})
	t.Run("empty", func(t *testing.T) {
		d, s := mouseFixture(t, 0, 82, 18)
		x, y := mousePoint(t, d, "no saved albums")
		mouseUnchanged(t, d, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
		if len(s.plays) != 0 {
			t.Fatal("empty pane activated")
		}
	})
	t.Run("account reset", func(t *testing.T) {
		d, s := mouseFixture(t, 40, 82, 18)
		mouseWheelText(t, d, "Artist 00", tea.MouseWheelDown)
		s.playback.Account = "new-account"
		d.pulse()
		// Explicit refresh publishes the new account's library; no automatic I/O.
		retrievalMenu(d, 2)
		mouseFirst(t, d, "Artist ", "Artist 00")
	})
}

func TestMouseTrackTableCaptionHeaderAndPaddingAreNotRows(t *testing.T) {
	d, s := mouseFixture(t, 1, 100, 25)
	d.key("enter")
	captionX, captionY := mousePoint(t, d, "Playlist 00")
	headerX, headerY := mousePoint(t, d, "title")
	_, rowY := mousePoint(t, d, "Song 00")
	for _, point := range [][2]int{{captionX, captionY}, {headerX, headerY}, {0, rowY + 1}} {
		mouseUnchanged(t, d,
			tea.MouseClickMsg{X: point[0], Y: point[1], Button: tea.MouseLeft},
			tea.MouseClickMsg{X: point[0], Y: point[1], Button: tea.MouseLeft})
	}
	if len(s.plays) != 0 || len(s.actions) != 0 {
		t.Fatal("table non-row input activated a track")
	}
}

func TestMouseAuthorizationConfirmationBlocksBrowser(t *testing.T) {
	s := &callbackService{driverService: driverService{
		library:  []music.Playlist{{ID: "spotify:playlist:auth", Name: "Auth playlist"}},
		playback: music.Playback{Ready: true},
	}}
	d := retrievalSession(t, s)
	d.pulse()
	x, y := mousePoint(t, d, "Auth playlist")
	if cmd := selectMenu(t, d, 1); cmd != nil {
		t.Fatal("authorization must require confirmation before starting work")
	}
	d.has("spotify library authorization", "Enter to authorize")
	mouseUnchanged(t, d,
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	if len(s.actions) != 0 {
		t.Fatal("authorization panel mouse input reached browser actions")
	}
}
