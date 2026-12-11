package ui_test

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// layoutAudioService supplies snapshots and cached playlist diagnostics through
// the same public service boundary used by the application.
type layoutAudioService struct {
	driverService
	playlist  music.Playlist
	problem   *music.Problem
	actionErr error
}

func (s *layoutAudioService) Snapshot() music.Playback { return s.playback }
func (s *layoutAudioService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION {
		r, err := s.driverService.Get(ctx, kind, id, q)
		r.State.RefreshProblem = s.problem
		return r, err
	}
	if kind == music.PLAYLIST {
		s.opens = append(s.opens, id)
		return music.Result{Value: music.PlaylistDetails{Playlist: s.playlist}, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts, RefreshProblem: s.problem}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}
func (s *layoutAudioService) Action(_ context.Context, a music.Action) error {
	s.actions = append(s.actions, a)
	if s.actionErr != nil {
		return s.actionErr
	}
	if a.Kind == "volume" {
		s.playback.Volume = int(a.Value)
	}
	if a.Kind == "toggle" {
		s.playback.Playing = !s.playback.Playing
	}
	return nil
}

func newLayoutAudioDriver(t *testing.T, s *layoutAudioService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	options := ui.Options{DataDir: t.TempDir()}
	d := &driver{t: t, model: ui.NewModel(t.Context(), s, options), service: &s.driverService}
	init := d.model.Init()
	batch, ok := init().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	d.pulse()
	return d
}
