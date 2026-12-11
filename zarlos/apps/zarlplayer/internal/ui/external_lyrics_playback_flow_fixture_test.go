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

// lyricsPlaybackService owns playback snapshots and lyric resource requests while
// the actual session owns the loader and timing writer.
type lyricsPlaybackService struct {
	driverService
	mu       sync.Mutex
	playback music.Playback
	document music.Lyrics
	source   string
	requests []string
	load     func(context.Context, string) (music.Lyrics, error)
	writes   []lyricsTimingWrite
	writeErr error
}

type lyricsTimingWrite struct {
	account, uri, source string
	offset               int64
}

func (s *lyricsPlaybackService) Snapshot() music.Playback {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.playback
}
func (s *lyricsPlaybackService) playing(p music.Playback) { s.mu.Lock(); s.playback = p; s.mu.Unlock() }
func (s *lyricsPlaybackService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.TRACK || q.Parts&music.LyricsPart == 0 {
		return s.driverService.Get(ctx, kind, id, q)
	}
	s.mu.Lock()
	s.requests = append(s.requests, id)
	load, doc, source := s.load, s.document, s.source
	s.mu.Unlock()
	if load != nil {
		var err error
		doc, err = load(ctx, id)
		if err != nil {
			return music.Result{}, err
		}
	}
	doc.TrackURI = id
	if doc.Source == "" {
		doc.Source = source
	}
	return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}, Lyrics: music.LyricsComponent{Document: doc, State: music.Ready}}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
}
func (s *lyricsPlaybackService) SetLyricsOffsetForAccount(_ context.Context, account, uri, source string, offset int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, lyricsTimingWrite{account, uri, source, offset})
	return s.writeErr
}
func (s *lyricsPlaybackService) SetLyricsOffset(context.Context, string, string, int64) error {
	panic("unscoped timing write")
}
func (s *lyricsPlaybackService) requestsSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.requests...)
}
func (s *lyricsPlaybackService) writesSnapshot() []lyricsTimingWrite {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]lyricsTimingWrite(nil), s.writes...)
}
func newLyricsSessionDriver(t *testing.T, s *lyricsPlaybackService, w, h int) *driver {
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
	d.resize(w, h)
	d.pulse()
	return d
}
func waitLyricsView(t *testing.T, d *driver, part string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		if strings.Contains(d.view(), part) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("lyrics view missing %q:\n%s", part, d.view())
}
