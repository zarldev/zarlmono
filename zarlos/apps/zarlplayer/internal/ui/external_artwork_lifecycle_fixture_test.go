package ui_test

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

const artworkTrackA = "spotify:track:0000000000000000000001"
const artworkTrackB = "spotify:track:0000000000000000000002"

type lifecycleArtworkService struct {
	driverService
	mu       sync.Mutex
	assets   map[string]music.Artwork
	requests []string
	physical map[string]int
	playback music.Playback
	blockURL string
	entered  chan struct{}
	canceled chan struct{}
}

func (s *lifecycleArtworkService) Snapshot() music.Playback {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.playback
}
func (s *lifecycleArtworkService) playing(track music.Track) {
	s.mu.Lock()
	s.playback.Track = track
	s.mu.Unlock()
}
func (s *lifecycleArtworkService) counts() ([]string, map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...), map[string]int{"A": s.physical["A"], "B": s.physical["B"]}
}
func (s *lifecycleArtworkService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION || kind == music.PLAYLIST {
		return s.driverService.Get(ctx, kind, id, q)
	}
	s.mu.Lock()
	s.requests = append(s.requests, string(kind)+":"+id)
	if kind == music.TRACK {
		url := "A"
		if id == artworkTrackB {
			url = "B"
		}
		track := music.Track{URI: id, Title: "Canonical " + url, ImageURL: url}
		asset := s.asset(url)
		s.mu.Unlock()
		return music.Result{Value: music.TrackDetails{Track: track}, Artwork: &music.ArtworkComponent{Asset: &asset}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	if kind == music.ARTWORK {
		if id == s.blockURL {
			entered, canceled := s.entered, s.canceled
			s.mu.Unlock()
			select {
			case entered <- struct{}{}:
			default:
			}
			<-ctx.Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
			return music.Result{}, ctx.Err()
		}
		asset := s.asset(id)
		s.mu.Unlock()
		return music.Result{Value: asset, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	s.mu.Unlock()
	return music.Result{}, music.ErrUnsupported
}
func (s *lifecycleArtworkService) asset(url string) music.Artwork { // called with mu held
	if a, ok := s.assets[url]; ok {
		return a
	}
	s.physical[url]++
	a := music.Artwork{ID: url, PNG: s.assets["fixture"].PNG, Width: 2, Height: 2, FallbackRows: []string{"▀▀▀▀▀▀▀▀▀", "▀▀▀▀▀▀▀▀▀", "▀▀▀▀▀▀▀▀▀", "▀▀▀▀▀▀▀▀▀", "▀▀▀▀▀▀▀▀▀"}, PreparedVersion: 1}
	s.assets[url] = a
	return a
}
func newLifecycleArtworkDriver(t *testing.T, s *lifecycleArtworkService) *driver {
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
	d.resize(100, 30)
	d.key("enter")
	return d
}
func waitArtworkView(t *testing.T, d *driver, part string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		if strings.Contains(d.view(), part) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("view never showed %q:\n%s", part, d.view())
}
func waitArtworkRequest(t *testing.T, s *lifecycleArtworkService, kind music.Kind, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		requests, _ := s.counts()
		for _, r := range requests {
			if r == string(kind)+":"+id {
				return
			}
		}
		runtime.Gosched()
	}
	t.Fatalf("request %s:%s not observed", kind, id)
}
