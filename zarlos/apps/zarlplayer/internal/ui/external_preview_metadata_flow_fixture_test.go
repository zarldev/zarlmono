package ui_test

import (
	"bytes"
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

const metadataAlbumA = "spotify:album:0000000000000000000001"
const metadataAlbumB = "spotify:album:0000000000000000000002"
const metadataArtist = "spotify:artist:0000000000000000000001"

type metadataCall struct {
	kind  music.Kind
	id    string
	query music.Query
}
type metadataService struct {
	driverService
	mu       sync.Mutex
	albums   map[string]music.Result
	tracks   map[string]music.Result
	calls    []metadataCall
	playback music.Playback
	blocked  chan struct{}
	entered  chan struct{}
	exited   chan struct{}
	once     sync.Once
	exitOnce sync.Once
}

func (s *metadataService) Snapshot() music.Playback {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.playback
}
func (s *metadataService) setPlayback(p music.Playback) { s.mu.Lock(); s.playback = p; s.mu.Unlock() }
func (s *metadataService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	s.mu.Lock()
	s.calls = append(s.calls, metadataCall{kind, id, q})
	var r music.Result
	var ok bool
	if kind == music.ALBUM {
		r, ok = s.albums[id]
	}
	if kind == music.TRACK {
		r, ok = s.tracks[id]
	}
	blocked, entered, exited := s.blocked, s.entered, s.exited
	if ok || (kind == music.ALBUM && blocked != nil) {
		s.mu.Unlock()
		if blocked != nil && kind == music.ALBUM {
			s.once.Do(func() { close(entered) })
			select {
			case <-blocked:
			case <-ctx.Done():
				s.exitOnce.Do(func() { close(exited) })
				return music.Result{}, ctx.Err()
			}
		}
		return r, nil
	}
	defer s.mu.Unlock()
	return s.driverService.Get(ctx, kind, id, q)
}
func (s *metadataService) requests(kind music.Kind, id string) []music.Query {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []music.Query
	for _, c := range s.calls {
		if c.kind == kind && c.id == id {
			out = append(out, c.query)
		}
	}
	return out
}
func (s *metadataService) setAlbum(r music.Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.albums == nil {
		s.albums = make(map[string]music.Result)
	}
	s.albums[metadataAlbumA] = r
}
func metadataResult(name, label, released string, tracks []music.Track) music.Result {
	return music.Result{Value: music.Album{ID: metadataAlbumA, Name: name, Label: label, Released: released, Tracks: tracks}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks | music.ArtworkPart}}
}
func metadataDriver(t *testing.T, s *metadataService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	session.AttachGraphics(&bytes.Buffer{})
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) < 3 {
		t.Fatal("missing startup commands")
	}
	d.send(batch[0]())
	d.resize(90, 30)
	return d
}
func metadataWait(t *testing.T, d *driver, marker string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		if strings.Contains(strings.Join(strings.Fields(d.view()), " "), marker) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("missing %q in view:\n%s", marker, d.view())
}
func metadataPreview(d *driver) string {
	view := d.view()
	if i := strings.LastIndex(view, "────────────────"); i >= 0 {
		return view[i:]
	}
	return view
}
func metadataAlbumColumn(d *driver) { d.key("right"); d.key("right") }
func metadataCallsStable(t *testing.T, d *driver, s *metadataService, n int) {
	t.Helper()
	for range 20 {
		d.pulse()
	}
	if got := len(s.requests(music.ALBUM, metadataAlbumA)); got != n {
		t.Fatalf("Get count=%d want %d", got, n)
	}
}
