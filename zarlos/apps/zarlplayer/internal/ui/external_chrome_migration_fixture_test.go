package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type chromeService struct {
	driverService
	refresh string
	problem *music.Problem
	lyrics  music.Lyrics
}

func (s *chromeService) Get(ctx context.Context, k music.Kind, id string, q music.Query) (music.Result, error) {
	if k == music.TRACK && q.Parts&music.LyricsPart != 0 {
		return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}, Lyrics: music.LyricsComponent{State: music.Ready, Document: s.lyrics}}}, nil
	}
	r, err := s.driverService.Get(ctx, k, id, q)
	if err == nil && k == music.PLAYLIST {
		p := r.Value.(music.PlaylistDetails)
		p.Playlist.RefreshError = s.refresh
		r.Value = p
		r.State.RefreshProblem = s.problem
	}
	return r, err
}
func chromeDriver(t *testing.T, s *chromeService, session bool) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	opts := ui.Options{DataDir: t.TempDir()}
	var m tea.Model
	if session {
		owned, err := ui.NewSession(t.Context(), s, opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(owned.Close)
		m = owned
	} else {
		m = ui.NewModel(t.Context(), s, opts)
	}
	d := &driver{t: t, model: m}
	batch := m.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	if s.playback.Ready {
		d.pulse()
	}
	return d
}
func chromeRows(d *driver) []string { return strings.Split(ansi.Strip(d.model.View().Content), "\n") }
