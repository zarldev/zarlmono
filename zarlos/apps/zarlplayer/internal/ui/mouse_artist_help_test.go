package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestMouseArtistAlbumAndSongViewportsKeepIndependentFocus(t *testing.T) {
	d, s := mouseFixture(t, 40, 90, 25)
	d.key("tab")
	d.key("enter")
	waitForNavigationView(t, d, "Song 00")
	mouseWheelText(t, d, "Song 00", tea.MouseWheelDown)
	mouseFirst(t, d, "Song ", "Song 03")
	d.has("▸ Album 00")
	if len(s.plays) != 0 || len(s.actions) != 0 {
		t.Fatal("inactive song wheel activated a track")
	}
	mouseClickText(t, d, "Song 04")
	d.key("e")
	if len(s.actions) != 1 || s.actions[0].Track.URI != "spotify:track:4" {
		t.Fatalf("song click did not select/focus visible row: %+v", s.actions)
	}
	if len(s.plays) != 0 {
		t.Fatal("first song click played")
	}
	mouseClickText(t, d, "Song 04")
	if len(s.plays) != 1 || s.plays[0].kind != music.TRACK || s.plays[0].id != "spotify:track:4" || s.plays[0].opts.Index != 4 || len(s.plays[0].opts.Context) != 40 {
		t.Fatalf("repeat song click lost album play context: %+v", s.plays)
	}
	// Scroll albums while the song pane remains focused. The album heading in
	// the right pane must still name the selected album, not the viewport top.
	x, y := mousePoint(t, d, "▸ Album 00")
	mouseWheel(d, x, y, tea.MouseWheelDown)
	line := strings.Split(d.view(), "\n")[y]
	if !strings.Contains(ansi.Cut(line, 0, 36), "Album 03") {
		t.Fatalf("album wheel did not move three rows:\n%s", d.view())
	}
	d.has("Album 00")
	d.key("e")
	if len(s.actions) != 2 || s.actions[1].Track.URI != "spotify:track:4" {
		t.Fatalf("album wheel changed song focus: %+v", s.actions)
	}
	// Navigation restores follow mode; choose a visible album after scrolling
	// again and verify that it, not the old off-screen cursor, opens.
	d.key("right")
	x, y = mousePoint(t, d, "▸ Album 00")
	mouseWheel(d, x, y, tea.MouseWheelDown)
	mouseClickText(t, d, "Album 04")
	d.has("▸ Album 04")
	mouseClickText(t, d, "▸ Album 04")
	d.has("Song 00")
	if got := s.requests(music.ALBUM, "spotify:album:mouse04"); len(got) == 0 {
		t.Fatal("repeat album click did not open visible album")
	}
}

func TestMouseArtistHeadingFocusNarrowAndStatusGuards(t *testing.T) {
	d, service := albumMigrationDriver(t, albumMigrationTracks(30))
	mouseClickText(t, d, "tracks")
	d.key("e")
	if len(service.actions) != 1 || service.actions[0].Track.URI != "spotify:track:0" {
		t.Fatalf("track heading did not focus without activating: %+v", service.actions)
	}
	if service.playID != "" {
		t.Fatal("track heading played")
	}
	mouseClickText(t, d, "albums")
	d.key("e")
	if len(service.actions) != 1 {
		t.Fatal("album heading left song pane focused")
	}
	// The footer belongs to the song viewport but is not a song row.
	x, y := mousePoint(t, d, "more tracks")
	mouseUnchanged(t, d, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	d.resize(69, 25)
	before := len(service.actions)
	mouseClick(d, 60, y)
	d.key("e")
	if len(service.actions) != before || service.playID != "" {
		t.Fatal("hidden narrow song pane accepted input")
	}
	d.resize(90, 25)
	service.playback.Account = "other-account"
	d.pulse()
	mouseClick(d, 55, y)
	d.key("e")
	if len(service.actions) != before {
		t.Fatal("account reset retained actionable songs")
	}
}

func TestMouseArtistWrappedStatusUsesRenderedAlbumRow(t *testing.T) {
	s := browseService([]music.SavedItem{{ID: "spotify:album:status", Name: "Status Album", ArtistIDs: []string{browseArtist}}})
	s.snapshots = map[music.Kind]map[string]retrievalSnapshot{music.ARTIST: {browseArtist: {err: music.ErrLibraryAuthorizationRequired}}}
	d := browseArtistDriver(t, s)
	d.resize(70, 25)
	browseArtistGet(t, s, d)
	x, y := mousePoint(t, d, "▸ Status Album")
	// The authorization message wraps in the 40%-width left pane. Its last
	// line is not an album, even though the selected row below it is clickable.
	mouseUnchanged(t, d, tea.MouseClickMsg{X: x, Y: y - 1, Button: tea.MouseLeft})
	mouseClick(d, x, y)
	if got := s.requests(music.ALBUM, "spotify:album:status"); len(got) == 0 {
		t.Fatal("click on selected album below wrapped status did not open")
	}
}

func TestMouseHelpWheelMovesThreeRowsAndClamps(t *testing.T) {
	d, s := mouseFixture(t, 40, 100, 18)
	d.key("h")
	x, y := mousePoint(t, d, "navigation")
	before := d.view()
	mouseUnchanged(t, d,
		tea.MouseWheelMsg{X: x, Y: 17, Button: tea.MouseWheelDown},
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	mouseWheel(d, x, y, tea.MouseWheelDown)
	after := strings.Split(d.view(), "\n")
	prior := strings.Split(before, "\n")
	if strings.TrimSpace(after[y]) != strings.TrimSpace(prior[y+3]) {
		t.Fatalf("Help wheel did not move three rendered rows:\nbefore:\n%s\nafter:\n%s", before, d.view())
	}
	for range 50 {
		mouseWheel(d, x, y, tea.MouseWheelDown)
	}
	last := d.view()
	mouseWheel(d, x, y, tea.MouseWheelDown)
	if d.view() != last {
		t.Fatal("Help did not clamp at bottom")
	}
	for range 50 {
		mouseWheel(d, x, y, tea.MouseWheelUp)
	}
	if d.view() != before {
		t.Fatal("Help did not return to top")
	}
	if len(s.plays) != 0 || len(s.actions) != 0 {
		t.Fatal("Help wheel activated playback")
	}
	d.key("esc")
	d.has("▸ Playlist 00")
}

func TestMouseCatalogWheelPagesWithoutChangingFocusedColumn(t *testing.T) {
	s := &catalogPagingService{}
	d := retrievalSession(t, s)
	d.resize(90, 18)
	submitCatalog(d)
	d.key("tab") // Albums is empty, but remains the keyboard-focused column.
	x, y := mousePoint(t, d, "Singer 0")
	for range 8 {
		mouseWheel(d, x, y, tea.MouseWheelDown)
	}
	if len(s.offsets) != 2 || s.offsets[0] != 0 || s.offsets[1] != 10 {
		t.Fatalf("wheel did not use bounded paging: %v", s.offsets)
	}
	d.has("Singer next")
	// Enter in the still-empty Albums column cannot open an Artist.
	d.key("enter")
	d.has("Singer 0", "no results")
	if len(s.requests(music.ARTIST, "spotify:artist:0000000000000000000000")) != 0 {
		t.Fatal("paging wheel changed column focus")
	}
}
