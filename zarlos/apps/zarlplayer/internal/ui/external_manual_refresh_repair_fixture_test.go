package ui_test

import (
	"context"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func newManualRefreshDriver(t *testing.T, s *manualRefreshService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	d.resize(90, 30)
	d.pulse()
	return d
}

// manualRefreshService serves successive snapshots of one TRACK resource. Each
// Pending result supplies the real loader with an Updated notification to follow.
type manualRefreshService struct {
	*lyricsPlaybackService
	mu      sync.Mutex
	doc     music.Lyrics
	updated chan struct{}
	reads   int
}

func (s *manualRefreshService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.TRACK || q.Parts&music.LyricsPart == 0 {
		return s.lyricsPlaybackService.Get(ctx, kind, id, q)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	doc := s.doc
	doc.Lines = append([]music.LyricLine(nil), doc.Lines...)
	doc.TrackURI = id
	return music.Result{
		Value: music.TrackDetails{Track: music.Track{URI: id}, Lyrics: music.LyricsComponent{Document: doc, State: music.Pending}},
		State: music.ReadState{State: music.Pending, Parts: q.Parts}, Updated: s.updated,
	}, nil
}

func (s *manualRefreshService) refresh(change func(*music.Lyrics)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.doc)
	old := s.updated
	s.updated = make(chan struct{})
	close(old)
}

func (s *manualRefreshService) readCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}
