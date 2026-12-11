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

const (
	swapOld   = "spotify:track:0000000000000000000001"
	swapNew   = "spotify:track:0000000000000000000002"
	swapThird = "spotify:track:0000000000000000000003"
)

type swapOutcome struct {
	result  music.Result
	err     error
	entered chan struct{}
	release <-chan struct{}
}
type swapService struct {
	driverService
	mu       sync.Mutex
	outcomes map[string]swapOutcome
	calls    map[string]int
}

// Snapshot is read under the same lock as account transitions in these fixtures.
func (s *swapService) Snapshot() music.Playback {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.driverService.playback
}
func (s *swapService) setPlayback(p music.Playback) {
	s.mu.Lock()
	s.driverService.playback = p
	s.mu.Unlock()
}
func (s *swapService) emptyCollection() {
	s.mu.Lock()
	s.driverService.library = nil
	s.mu.Unlock()
}

func (s *swapService) Get(ctx context.Context, k music.Kind, id string, q music.Query) (music.Result, error) {
	if k != music.TRACK {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.driverService.Get(ctx, k, id, q)
	}
	s.mu.Lock()
	o := s.outcomes[id]
	s.calls[id]++
	s.mu.Unlock()
	if o.entered != nil {
		select {
		case o.entered <- struct{}{}:
		default:
		}
	}
	if o.release != nil {
		select {
		case <-o.release:
		case <-ctx.Done():
			return music.Result{}, ctx.Err()
		}
	}
	return o.result, o.err
}
func (s *swapService) set(id string, o swapOutcome) { s.mu.Lock(); s.outcomes[id] = o; s.mu.Unlock() }
func (s *swapService) count(id string) int          { s.mu.Lock(); defer s.mu.Unlock(); return s.calls[id] }
func swapPNG(v uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.Set(x, y, color.RGBA{R: v, G: 255 - v, A: 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}
func swapTrack(id, title, url string) music.Track {
	return music.Track{URI: id, Title: title, Artist: title + " artist", Album: title + " album", Label: title + " label", Released: "2001", DurationMS: 65000, ImageURL: url}
}
func swapReady(track music.Track, pixels []byte, rows string) music.Result {
	return music.Result{Value: music.TrackDetails{Track: track}, State: music.ReadState{State: music.Ready}, Artwork: &music.ArtworkComponent{State: music.Ready, Asset: &music.Artwork{ID: track.ImageURL, PNG: pixels, Width: 2, Height: 2, FallbackRows: []string{rows, rows, rows, rows, rows}, PreparedVersion: 1}}}
}

type swapHarness struct {
	d          *driver
	s          *swapService
	output     *bytes.Buffer
	graphics   *ui.GraphicsOutput
	old, other []byte
}

func newSwapHarness(t *testing.T) *swapHarness { return newSwapHarnessMode(t, true) }

func newSwapHarnessMode(t *testing.T, native bool) *swapHarness {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old, other := swapPNG(31), swapPNG(219)
	tracks := []music.Track{swapTrack(swapOld, "Old CASE", "old-cover"), swapTrack(swapNew, "New CASE", "new-cover"), swapTrack(swapThird, "Third CASE", "third-cover")}
	s := &swapService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:swap", Name: "Swap playlist", Tracks: tracks}}, playback: music.Playback{Ready: true}}, outcomes: map[string]swapOutcome{}, calls: map[string]int{}}
	s.set(swapOld, swapOutcome{result: swapReady(tracks[0], old, "AAAAAAAAAA")})
	s.set(swapNew, swapOutcome{result: swapReady(tracks[1], other, "BBBBBBBBBB")})
	s.set(swapThird, swapOutcome{result: swapReady(tracks[2], swapPNG(111), "CCCCCCCCCC")})
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	b := &bytes.Buffer{}
	var g *ui.GraphicsOutput
	if native {
		g = session.AttachGraphics(b)
	}
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library command")
	}
	d.send(batch[0]())
	d.resize(100, 30)
	d.key("enter")
	h := &swapHarness{d: d, s: s, output: b, graphics: g, old: old, other: other}
	if native {
		h.flush("\x1b[?1049h")
		h.wait(t, "Old CASE")
		deadline := time.Now().Add(3 * time.Second)
		placed := false
		for time.Now().Before(deadline) {
			h.d.pulse()
			if out := h.flush("initial\n"); strings.Contains(out, fmt.Sprintf("a=p,i=%d,", ui.GraphicsPreviewID(old))) {
				placed = true
				break
			}
			runtime.Gosched()
		}
		if !placed {
			t.Fatalf("initial old cover not placed, calls=%d view=%s output=%q", s.count(swapOld), h.d.view(), h.flush("diagnostic\n"))
		}
	} else {
		h.waitRows(t, "AAAAAAAAAA")
	}
	return h
}

func (h *swapHarness) flush(text string) string {
	if h.graphics == nil {
		return ""
	}
	h.output.Reset()
	h.d.model.View()
	_, _ = h.graphics.WriteString("\x1b[2J" + text)
	return h.output.String()
}

func (h *swapHarness) previewText() string {
	view := h.d.view()
	if at := strings.LastIndex(view, "────────────────"); at >= 0 {
		return view[at:]
	}
	return view
}

func (h *swapHarness) wait(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.d.pulse()
		if strings.Contains(h.previewText(), marker) {
			if marker != "New CASE" || h.s.count(swapNew) > 0 {
				return
			}
		}
		runtime.Gosched()
	}
	t.Fatalf("preview did not show %q after Get:\n%s", marker, h.d.view())
}

func (h *swapHarness) waitRows(t *testing.T, rows string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.d.pulse()
		if h.s.count(swapOld) > 0 && strings.Contains(h.previewText(), rows) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("prepared rows %q not visible:\n%s", rows, h.d.view())
}
func (h *swapHarness) entered(t *testing.T, c <-chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.d.pulse()
		select {
		case <-c:
			return
		default:
			runtime.Gosched()
		}
	}
	t.Fatal("provider Get not entered")
}
func assertSwapFrame(t *testing.T, out string, pixels []byte) {
	t.Helper()
	id := ui.GraphicsPreviewID(pixels)
	if !strings.Contains(out, fmt.Sprintf("a=p,i=%d,", id)) {
		t.Fatalf("preview placement %d missing: %q", id, out)
	}
}
