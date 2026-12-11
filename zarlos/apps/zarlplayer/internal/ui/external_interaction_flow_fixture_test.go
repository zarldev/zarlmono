package ui_test

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// flowSelectionService exposes the startup fact through the production Get boundary.
type flowSelectionService struct {
	driverService
	selection music.PlaybackSelection
	state     music.State
	calls     int
	wrong     bool
	played    int
}

func (s *flowSelectionService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION && id == "last-played" {
		s.calls++
		if q.Policy != music.LocalOnly || q.Parts != music.Metadata || q.Search != "" {
			s.wrong = true
		}
		return music.Result{Value: s.selection.Clone(), State: music.ReadState{State: s.state}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}
func (s *flowSelectionService) PlayEntity(ctx context.Context, kind music.Kind, id string, options music.PlayOptions) (music.Playback, error) {
	s.played++
	return s.driverService.PlayEntity(ctx, kind, id, options)
}
func flowSelectionFixture() music.PlaybackSelection {
	return music.PlaybackSelection{TrackURI: "spotify:track:repeat", ContextID: "spotify:playlist:1234567890123456789012", ContextName: "Recent", Tracks: []music.Track{
		{URI: "spotify:track:repeat", Title: "First"},
		{URI: "unavailable:item", Title: "Unavailable or unsupported playlist item"},
		{URI: "spotify:track:repeat", Title: "Second", Artist: "Artist"},
	}, Index: 2}
}
func flowSelectionDriver(t *testing.T, s *flowSelectionService) (*driver, []tea.Cmd) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := ui.NewModel(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	d := &driver{t: t, model: m}
	batch, ok := m.Init()().(tea.BatchMsg)
	if !ok || len(batch) < 2 {
		t.Fatal("missing startup collection/selection commands")
	}
	d.resize(100, 30)
	return d, batch
}
