package ui_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

const renditionTrackA = "spotify:track:0000000000000000000001"
const renditionTrackB = "spotify:track:0000000000000000000002"

// renditionSource serves both artwork requests and track details through the
// same URL-keyed asset cache. loads counts cache misses, not fixture invocations.
type renditionSource struct {
	driverService
	mu        sync.Mutex
	playback  music.Playback
	originals map[string][]byte
	assets    map[string]music.Artwork
	loads     map[string]int
	gets      map[music.Kind]map[string]int
	tracks    map[string]music.Track
}

func (s *renditionSource) Snapshot() music.Playback {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.playback
}

func (s *renditionSource) asset(url string) music.Artwork { // mu held
	if asset, ok := s.assets[url]; ok {
		return asset
	}
	pixels := s.originals[url]
	s.loads[url]++
	asset := music.Artwork{ID: url, PNG: pixels, Width: 2, Height: 2, FallbackRows: []string{"AAAAAAAAAA", "AAAAAAAAAA", "AAAAAAAAAA", "AAAAAAAAAA", "AAAAAAAAAA"}, PreparedVersion: 1}
	s.assets[url] = asset
	return asset
}

func (s *renditionSource) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.ARTWORK && kind != music.TRACK {
		return s.driverService.Get(ctx, kind, id, q)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gets[kind] == nil {
		s.gets[kind] = make(map[string]int)
	}
	s.gets[kind][id]++
	state := music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}
	if kind == music.ARTWORK {
		asset := s.asset(id)
		return music.Result{Value: asset, State: state}, nil
	}
	track := s.tracks[id]
	asset := s.asset(track.ImageURL)
	return music.Result{Value: music.TrackDetails{Track: track}, State: state, Artwork: &music.ArtworkComponent{State: music.Ready, Asset: &asset}}, nil
}

func (s *renditionSource) counts(url, track string) (int, int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads[url], s.gets[music.ARTWORK][url], s.gets[music.TRACK][track]
}

func renditionPixels(v uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.Set(x, y, color.RGBA{R: v, G: 255 - v, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func newRenditionDriver(t *testing.T) (*driver, *renditionSource, *bytes.Buffer, *ui.GraphicsOutput, []byte, []byte) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a, b := renditionPixels(33), renditionPixels(201)
	row := music.Track{URI: renditionTrackA, Title: "Older row", Artist: "Older artist", Album: "Same album", ImageURL: "older-small-rendition"}
	other := music.Track{URI: renditionTrackB, Title: "Other row", Artist: "Other artist", Album: "Same album", ImageURL: "B"}
	canonical := row
	canonical.Title, canonical.Artist, canonical.ImageURL = "Canonical title", "Canonical artist", "A"
	s := &renditionSource{
		driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:rendition", Name: "Rendition playlist", Tracks: []music.Track{row, other}}}},
		playback:      music.Playback{Ready: true, Track: canonical},
		originals:     map[string][]byte{"A": a, "B": b}, assets: make(map[string]music.Artwork), loads: make(map[string]int), gets: make(map[music.Kind]map[string]int),
		tracks: map[string]music.Track{renditionTrackA: canonical, renditionTrackB: other},
	}
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	output := &bytes.Buffer{}
	graphics := session.AttachGraphics(output)
	if _, err := graphics.WriteString("\x1b[?1049h"); err != nil {
		t.Fatal(err)
	}
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) < 3 {
		t.Fatal("missing library command")
	}
	d.send(batch[0]())
	d.resize(100, 30)
	d.key("enter")
	return d, s, output, graphics, a, b
}

func renditionFrame(d *driver, output *bytes.Buffer, graphics *ui.GraphicsOutput) string {
	output.Reset()
	d.model.View()
	_, _ = graphics.WriteString("\x1b[2Jframe\n")
	return output.String()
}

func renditionWait(t *testing.T, d *driver, output *bytes.Buffer, graphics *ui.GraphicsOutput, marker string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		frame := renditionFrame(d, output, graphics)
		if strings.Contains(frame, marker) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("missing graphics %q; view:\n%s", marker, d.view())
}

func renditionPreview(d *driver) string {
	view := d.view()
	if at := strings.LastIndex(view, "────────────────"); at >= 0 {
		return view[at:]
	}
	return view
}

func renditionPlacement(pixels []byte, preview bool) string {
	id := ui.GraphicsImageID(pixels)
	if preview {
		id = ui.GraphicsPreviewID(pixels)
	}
	return fmt.Sprintf("a=p,i=%d,", id)
}
