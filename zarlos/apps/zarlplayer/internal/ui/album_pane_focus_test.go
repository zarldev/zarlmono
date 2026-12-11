package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestAlbumSongFocusNavigationAndPlayback(t *testing.T) {
	d, service := albumMigrationDriver(t, albumMigrationTracks(18))
	d.key("tab")
	d.has("▸  1 Song 00")
	for range 12 {
		d.key("j")
	}
	before := d.view()
	if !strings.Contains(before, "▸ 13 Song 12") || strings.Contains(before, "Song 00") {
		t.Fatalf("song cursor not scrolled: %s", before)
	}
	if d.view() != before {
		t.Fatal("draw mutated focus")
	}
	d.key("e")
	if len(service.actions) != 1 || service.actions[0].Track.URI != "spotify:track:12" {
		t.Fatalf("enqueue: %+v", service.actions)
	}
	d.key("enter")
	if len(service.playOptions.Context) != 18 || service.playOptions.Context[0].ID != "spotify:track:0" || service.playOptions.Context[12].ID != "spotify:track:12" || service.playOptions.Index != 12 || service.playID != "spotify:track:12" || service.playKind != music.TRACK {
		t.Fatalf("album play context: %+v index=%d id=%q kind=%v", service.playOptions.Context, service.playOptions.Index, service.playID, service.playKind)
	}
	d.key("tab")
	d.key("shift+tab")
	d.has("▸ 13 Song 12")
	d.key("left")
	d.key("right")
	d.key("esc")
	d.has("Album A")
	d.key("esc")
	d.has("playlists", "artists", "albums")
}

func TestAlbumSongFocusGuardsAndRefresh(t *testing.T) {
	d, service := albumMigrationDriver(t, albumMigrationTracks(3))
	d.key("right")
	for range 8 {
		d.key("down")
	}
	d.has("▸ 3 Song 02")
	d.key("e")
	if len(service.actions) != 1 || service.actions[0].Track.URI != "spotify:track:2" {
		t.Fatalf("song cursor failed to clamp: %+v", service.actions)
	}
	service.setAlbum(music.Result{Value: music.Album{ID: paneAlbumA, Name: "Album A", Tracks: []music.Track{{URI: "one", Title: "One"}}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}})
	waitForNavigationView(t, d, "One")
	d.has("One")
	d.key("e")
	if len(service.actions) != 2 || service.actions[1].Track.URI != "one" {
		t.Fatalf("refresh did not clamp: %+v", service.actions)
	}
	service.playback.Account = "other"
	d.pulse()
	d.key("e")
	if len(service.actions) != 2 {
		t.Fatalf("cross-account track usable: %+v", service.actions)
	}
	d.key("tab")
	d.key("e")
	if len(service.actions) != 2 {
		t.Fatal("loading pane accepted focus")
	}
	service.playback.Account = ""
	service.setAlbum(music.Result{Value: music.Album{ID: paneAlbumA, Name: "Album A"}, State: music.ReadState{State: music.Ready, Parts: music.Metadata}})
	d.pulse()
	d.key("tab")
	d.key("e")
	if len(service.actions) != 2 {
		t.Fatal("empty pane accepted focus")
	}
	d.resize(60, 25)
	d.key("right")
	d.key("e")
	if len(service.actions) != 2 {
		t.Fatal("narrow pane accepted focus")
	}
	d.resize(90, 25)
	d.key("j")
	d.key("e")
	if len(service.actions) != 2 {
		t.Fatal("album change retained song cursor")
	}
}

func TestAlbumSongFocusResetsOnAlbumAndViewChange(t *testing.T) {
	d, service := albumMigrationDriver(t, albumMigrationTracks(4))
	d.key("tab")
	d.key("j")
	d.key("left")
	d.key("j")
	d.key("e")
	if len(service.actions) != 0 {
		t.Fatalf("previous album song available after selection change: %+v", service.actions)
	}
	d.pulse()
	d.key("tab")
	d.key("e")
	if len(service.actions) != 0 {
		t.Fatal("album key change retained focus")
	}
	d.key("k")
	waitForNavigationView(t, d, "Song 00")
	d.key("tab")
	d.key("e")
	if len(service.actions) != 1 || service.actions[0].Track.URI != "spotify:track:0" {
		t.Fatalf("album cursor not reset: %+v", service.actions)
	}
	d.key("backspace")
	d.key("enter")
	d.key("e")
	if len(service.actions) != 1 {
		t.Fatalf("artist view change retained previous focus: %+v\n%s", service.actions, d.view())
	}
}

func TestAlbumPaneViewGeometryAndResizeGuards(t *testing.T) {
	for _, h := range []int{22, 23, 24, 25} {
		for _, hidden := range []bool{false, true} {
			for _, refresh := range []bool{false, true} {
				d, service := albumMigrationDriver(t, albumMigrationTracks(8))
				d.resize(90, h)
				if hidden {
					d.key("v")
				}
				if refresh {
					result := service.album(paneAlbumA)
					result.State.State = music.Pending
					service.setAlbum(result)
					d.pulse()
				}
				view := d.view()
				visible := strings.Contains(view, "Song 00")
				if !hidden && !refresh && h == 22 && !visible {
					t.Fatal("compact banner must release room for album song at height 22")
				}
				d.key("tab")
				d.key("e")
				if got := len(service.actions) == 1; got != (visible && (!hidden || refresh)) {
					t.Fatalf("height=%d hidden=%v refresh=%v actionable=%v visible=%v: %s", h, hidden, refresh, got, visible, view)
				}
				if visible {
					beforeResize := len(service.actions)
					if hidden {
						d.key("v")
					}
					d.resize(90, 10)
					d.key("e")
					if len(service.actions) != beforeResize {
						t.Fatal("resized invisible song enqueued")
					}
					if strings.Contains(d.view(), "Song 00") {
						t.Fatal("expected no song row after resize")
					}
				}
			}
		}
	}
}

func TestAlbumPaneFocusedMarkerFooterAndCompletionName(t *testing.T) {
	d, service := albumMigrationDriver(t, albumMigrationTracks(18))
	d.key("tab")
	d.key("down")
	d.key("down")
	d.has("▸ Album A", "▸  3 Song 02")
	for range 30 {
		d.key("down")
	}
	view := d.view()
	if strings.Contains(view, "0 more tracks") || !strings.Contains(view, "earlier tracks") || !strings.Contains(view, "▸ 18 Song 17") {
		t.Fatalf("end footer: %s", view)
	}
	pending := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
	if pending == nil {
		t.Fatal("missing play command")
	}
	msg := pending()
	d.key("backspace")
	d.send(msg)
	if service.playOptions.Index != 17 || service.playID != "spotify:track:17" || !strings.Contains(d.view(), "Album A") {
		t.Fatalf("play completion lost album context: id=%q view=%s", service.playID, d.view())
	}
}
