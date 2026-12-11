package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func playNextKey() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'e', Mod: uv.ModCtrl} }

func TestPlayNextBrowsingTargets(t *testing.T) {
	for _, page := range []string{"tracks", "saved search", "queue"} {
		t.Run(page, func(t *testing.T) {
			d, s := queueNavigationDriver(t)
			want := "spotify:track:01"
			switch page {
			case "tracks":
				d.key("enter")
			case "saved search":
				d.key("s")
				d.key("Song")
				d.key("enter")
			case "queue":
				d.key("q")
				want = "queue:1"
			}
			d.key("down")
			before := len(s.actions)
			d.run(d.send(playNextKey()))
			if len(s.actions) != before+1 || s.actions[before].Kind != "play-next" || s.actions[before].Track.URI != want {
				t.Fatalf("wrong Play next target: %+v", s.actions)
			}
			d.has("queued next:")
			// The ordinary enqueue shortcut remains independent.
			d.key("e")
			if got := s.actions[len(s.actions)-1]; got.Kind != "enqueue" || got.Track.URI != want {
				t.Fatalf("enqueue changed: %+v", got)
			}
		})
	}
}

func TestPlayNextCatalogAndArtistSongs(t *testing.T) {
	t.Run("catalog", func(t *testing.T) {
		d, s := catalogFixture(t)
		submitCatalog(d)
		d.key("tab")
		d.key("tab")
		d.run(d.send(playNextKey()))
		if len(s.actions) != 1 || s.actions[0].Kind != "play-next" || s.actions[0].Track.URI != "spotify:track:one" {
			t.Fatalf("catalog Play next: %+v", s.actions)
		}
		d.has("queued next: Unsaved Song")
	})
	t.Run("artist songs", func(t *testing.T) {
		d, s := albumMigrationDriver(t, albumMigrationTracks(3))
		d.key("tab")
		d.key("down")
		d.run(d.send(playNextKey()))
		if len(s.actions) != 1 || s.actions[0].Kind != "play-next" || s.actions[0].Track.URI != "spotify:track:1" {
			t.Fatalf("artist Play next: %+v", s.actions)
		}
	})
}

func TestPlayNextFocusAndNoTrackGuards(t *testing.T) {
	d, s := queueNavigationDriver(t)
	before := len(s.actions)
	d.run(d.send(playNextKey()))
	d.has("select a track to queue next")
	if len(s.actions) != before {
		t.Fatal("queued a library heading")
	}
	d.key("enter")
	for _, overlay := range []string{"s", "h", "m", "f", "d"} {
		t.Run(overlay, func(t *testing.T) {
			d.key(overlay)
			before := len(s.actions)
			d.run(d.send(playNextKey()))
			if len(s.actions) != before {
				t.Fatal("Play next escaped focused panel")
			}
			d.key("esc")
		})
	}
}

func TestPlayNextCompletionUsesDispatchedTrack(t *testing.T) {
	for _, track := range []music.Track{
		{URI: "first", Artist: "First artist", Title: "First"},
		{URI: "first", Title: "First"},
		{URI: "first"},
		{URI: "first", Artist: "A\x1b[31m\nArtist", Title: "Song\r\x1b[32m" + strings.Repeat("x", 200)},
	} {
		t.Run(track.Title, func(t *testing.T) {
			s := &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{track, {URI: "second", Title: "Second"}}}}}
			d := remainingPagesDriver(t, s)
			d.key("enter")
			cmd := d.send(playNextKey())
			if cmd == nil {
				t.Fatal("missing Play next command")
			}
			d.key("down")
			d.run(cmd)
			if len(s.actions) != 1 || s.actions[0].Track.URI != "first" {
				t.Fatalf("selection replaced dispatched track: %+v", s.actions)
			}
			lines := strings.Split(d.view(), "\n")
			footer := lines[len(lines)-1]
			if !strings.Contains(footer, "queued next") || strings.Contains(footer, "Second") || strings.ContainsAny(footer, "\x1b\r") || len([]rune(footer)) > 90 {
				t.Fatalf("unsafe or incorrect footer: %q", footer)
			}
		})
	}
}

func TestPlayNextFailureDoesNotClaimSuccess(t *testing.T) {
	s := &enqueueFailureService{driverService: driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: "first", Title: "First"}}}}}}
	d := remainingPagesDriver(t, s)
	d.key("enter")
	d.run(d.send(playNextKey()))
	d.has("enqueue failed")
	if strings.Contains(d.view(), "queued next") {
		t.Fatal("failed action claimed success")
	}
}
