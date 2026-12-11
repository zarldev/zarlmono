package ui_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// idleService keeps the externally observed playback snapshot synchronized with updates.
type idleService struct {
	driverService
	mu sync.Mutex
}

func (s *idleService) Snapshot() music.Playback     { s.mu.Lock(); defer s.mu.Unlock(); return s.playback }
func (s *idleService) setPlayback(p music.Playback) { s.mu.Lock(); s.playback = p; s.mu.Unlock() }

func (s *idleService) Get(ctx context.Context, k music.Kind, id string, q music.Query) (music.Result, error) {
	if k == music.COLLECTION && q.Search != "" && len(s.library) > 0 {
		return music.Result{Value: music.CollectionDetails{Tracks: s.library[0].Tracks}, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}}, nil
	}
	return s.driverService.Get(ctx, k, id, q)
}

func idleRows(d *driver, w, h int) []string {
	d.t.Helper()
	raw := d.model.View().Content
	b := galleryScreen(raw, w, h)
	rows := strings.Split(ansi.Strip(b.Render()), "\n")
	if len(rows) < h {
		d.t.Fatalf("rendered %d rows, want %d", len(rows), h)
	}
	return rows[:h]
}

func idleFixture(t *testing.T, s *idleService, w, h int) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	out := &bytes.Buffer{}
	session.AttachGraphics(out)
	d := &driver{t: t, model: session}
	init, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(init) < 3 {
		t.Fatal("missing startup commands")
	}
	d.send(init[0]())
	d.resize(w, h)
	if s.Snapshot().Ready {
		idlePulse(d)
	}
	return d
}

func idlePulse(d *driver) {
	d.t.Helper()
	batch := d.model.Init()().(tea.BatchMsg)
	d.send(batch[2]()) // fake-clock timer, never a real sleep
}

func idleState(d *driver, s *idleService, p music.Playback) {
	s.setPlayback(p)
	idlePulse(d)
}

func idleCellRow(rows []string, marker string) int {
	for i, row := range rows {
		if strings.Contains(row, marker) {
			return i
		}
	}
	return -1
}

func idleNavigate(t *testing.T, d *driver, page string) {
	t.Helper()
	switch page {
	case "Library":
	case "Tracks":
		d.key("enter")
	case "Queue":
		d.key("q")
	case "Artist":
		d.key("tab")
		d.key("enter")
	case "Saved Search":
		d.key("s")
		d.key("R")
		d.key("enter")
	}
}

type idleArtworkService struct {
	*idleService
	track  music.Track
	pixels []byte
}

func (s *idleArtworkService) Get(ctx context.Context, k music.Kind, id string, q music.Query) (music.Result, error) {
	if k == music.ARTWORK && id == s.track.ImageURL {
		return music.Result{Value: music.Artwork{ID: id, PNG: s.pixels, Width: 2, Height: 2, PreparedVersion: 1}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	if k == music.TRACK && id == s.track.URI {
		return music.Result{Value: music.TrackDetails{Track: s.track}, State: music.ReadState{State: music.Ready}, Artwork: &music.ArtworkComponent{State: music.Ready, Asset: &music.Artwork{ID: s.track.ImageURL, PNG: s.pixels, Width: 2, Height: 2, PreparedVersion: 1}}}, nil
	}
	return s.idleService.Get(ctx, k, id, q)
}
func idleArtworkFixture(t *testing.T, s *idleArtworkService) (*driver, *bytes.Buffer, *ui.GraphicsOutput) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	out := &bytes.Buffer{}
	g := session.AttachGraphics(out)
	d := &driver{t: t, model: session}
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.resize(100, 30)
	return d, out, g
}

func idleWithClock(t *testing.T, fn func(*testing.T)) { synctest.Test(t, fn) }

func idleList(n int) []music.Playlist {
	result := make([]music.Playlist, n)
	for i := range result {
		result[i] = music.Playlist{ID: fmt.Sprintf("list-%d", i), Name: fmt.Sprintf("Row %03d", i)}
	}
	return result
}
