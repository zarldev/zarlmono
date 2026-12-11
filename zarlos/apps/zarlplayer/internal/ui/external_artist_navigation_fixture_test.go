package ui_test

import (
	"context"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

const (
	externalArtistOne = "spotify:artist:0000000000000000000001"
	externalArtistTwo = "spotify:artist:0000000000000000000002"
	externalTrackOne  = "spotify:track:0000000000000000000001"
)

// artistNavigationService records only observable Get and playback operations.
// Preview reads can run concurrently with foreground navigation.
type artistNavigationService struct {
	driverService
	mu       sync.Mutex
	pages    map[string]music.AlbumPage
	credits  map[string][]music.Artist
	failures map[music.Kind]error
	reads    []music.Ref
	plays    int
}

func (s *artistNavigationService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, music.Ref{Kind: kind, ID: id})
	if err := s.failures[kind]; err != nil {
		return music.Result{}, err
	}
	state := music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}
	switch kind {
	case music.TRACK:
		return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}, Artists: s.credits[id]}, State: state}, nil
	case music.ARTIST:
		page := s.pages[id]
		page.ArtistURI = id
		return music.Result{Value: music.ArtistDetails{Albums: page}, State: state}, nil
	default:
		return s.driverService.Get(ctx, kind, id, q)
	}
}
func (s *artistNavigationService) PlayEntity(ctx context.Context, kind music.Kind, id string, opts music.PlayOptions) (music.Playback, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plays++
	return s.driverService.PlayEntity(ctx, kind, id, opts)
}
func (s *artistNavigationService) readCount(kind music.Kind, id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, r := range s.reads {
		if r.Kind == kind && (id == "" || r.ID == id) {
			count++
		}
	}
	return count
}
func artistNavigationDriver(t *testing.T, s *artistNavigationService) *driver {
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
		t.Fatal("missing startup collection command")
	}
	d.send(batch[0]())
	d.resize(90, 25)
	return d
}
