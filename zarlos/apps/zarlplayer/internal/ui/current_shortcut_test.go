package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// The current-context capability is intentionally optional on the public service.
type shortcutCurrentService struct {
	*driverService
	tracks []music.Track
	index  int
}

func (s *shortcutCurrentService) PlayingContext() ([]music.Track, int) {
	return s.tracks, s.index
}

func currentShortcutDriver(t *testing.T, s *shortcutCurrentService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := &driver{t: t, model: ui.NewModel(t.Context(), s, ui.Options{DataDir: t.TempDir()}), service: s.driverService}
	batch, ok := d.model.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	d.resize(90, 24)
	return d
}

func TestCurrentShortcutFromAlbumsAndFullscreen(t *testing.T) {
	for _, overlay := range []string{"", "art"} {
		t.Run("overlay="+overlay, func(t *testing.T) {
			tracks := []music.Track{{URI: "one", Title: "First"}, {URI: "two", Title: "Current CASE"}, {URI: "three", Title: "Last"}}
			f := &shortcutCurrentService{driverService: &driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: "artist", Name: "Artist CASE"}}, ArtistState: "ready", AlbumState: "ready"}, playback: music.Playback{Ready: true, Track: tracks[1]}}, tracks: tracks, index: 1}
			d := currentShortcutDriver(t, f)
			d.key("tab")
			d.key("enter")
			if overlay != "" {
				d.key("f")
			}
			before := len(f.opens)
			d.key("c")
			d.has("now playing", "Current CASE")
			if strings.Contains(d.view(), "fullscreen") {
				t.Fatal("current shortcut retained artwork overlay")
			}
			d.key("e")
			if len(f.actions) != 1 || f.actions[0].Track.URI != "two" || f.actions[0].Kind != "enqueue" {
				t.Fatalf("current selection: %+v", f.actions)
			}
			if len(f.opens) != before {
				t.Fatalf("current shortcut loaded metadata: %v", f.opens)
			}
		})
	}
	f := &shortcutCurrentService{driverService: &driverService{}}
	d := currentShortcutDriver(t, f)
	d.key("s")
	d.key("c")
	d.has("> c▏")
	d.key("esc")
	d.key("c")
	d.has("nothing playing")
	if len(f.actions) != 0 || len(f.opens) != 0 {
		t.Fatalf("empty current shortcut dispatched work: actions=%v opens=%v", f.actions, f.opens)
	}
}
