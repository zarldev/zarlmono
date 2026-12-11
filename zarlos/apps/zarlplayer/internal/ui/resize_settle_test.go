package ui_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"

	tea "charm.land/bubbletea/v2"
)

// resizeCommands preserves the raw wake and deferred settle command contract.
func resizeCommands(t *testing.T, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("resize returned no commands")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("resize must return raw wake and one settle timer: %T", cmd())
	}
	_, ok = batch[0]().(tea.RawMsg)
	if !ok {
		t.Fatal("immediate command is not raw")
	}
	return batch[1]
}

func resizeArtworkDriver(t *testing.T) (*driver, *bytes.Buffer, *ui.GraphicsOutput) {
	t.Helper()
	pixels := swapPNG(31)
	track := swapTrack(swapOld, "Old CASE", "resize-cover")
	s := &previewParityService{driverService: driverService{playback: music.Playback{Ready: true, Track: track}, library: []music.Playlist{{ID: "p", Name: "P", Tracks: []music.Track{track}}}}, results: map[string]music.Result{track.URI: swapReady(track, pixels, "AAAAAAAAAA"), track.ImageURL: {Value: music.Artwork{ID: track.ImageURL, PNG: pixels, Width: 2, Height: 2}}}, calls: map[string]int{}}
	d, _, b, o := previewParityDriver(t, s)
	previewParityFlush(d, b, o)
	_, _ = o.WriteString("\x1b[?1049h")
	previewParityWait(t, d, func() bool { return s.count(track.ImageURL) > 0 })
	previewParityWait(t, d, func() bool { return strings.Contains(previewParityFlush(d, b, o), "a=t,") })
	return d, b, o
}
func TestResizeSettleReuploadsAfterTerminalReflow(t *testing.T) {
	d, b, o := resizeArtworkDriver(t)
	d.key("f")
	previewParityFlush(d, b, o)
	_, first := d.model.Update(tea.WindowSizeMsg{Width: 108, Height: 31})
	oldTick := resizeCommands(t, first)
	if got := previewParityFlush(d, b, o); strings.Count(got, "a=t,") != 1 || !strings.Contains(got, "a=p,i=") {
		t.Fatalf("immediate resize should upload pixels: %q", got)
	}
	_, second := d.model.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	latestTick := resizeCommands(t, second)
	previewParityFlush(d, b, o)
	oldEvent := oldTick() // Timer commands are single-use; replay the resulting event.
	if _, stale := d.model.Update(oldEvent); stale != nil {
		t.Fatal("stale resize timer invalidated current pixels")
	}
	if _, identical := d.model.Update(tea.WindowSizeMsg{Width: 110, Height: 32}); identical != nil {
		t.Fatal("identical size started another resize timer")
	}
	before := d.model.View().Content
	_, repaint := d.model.Update(latestTick())
	if repaint == nil {
		t.Fatal("latest resize did not wake image serializer")
	}
	if after := d.model.View().Content; after != before {
		t.Fatal("settled resize changed text instead of repainting pixels")
	}
	got := previewParityFlush(d, b, o)
	if strings.Count(got, "a=t,") != 1 || !strings.Contains(got, "a=p,i=") || !strings.Contains(got, ",z=-1,") || !strings.Contains(got, "c=40,r=20") || !strings.Contains(got, "a=d,d=I") {
		t.Fatalf("settled repaint missing fullscreen pixels: %q", got)
	}
	if _, cmd := d.model.Update(oldEvent); cmd != nil {
		t.Fatal("old timer repainted after latest settle")
	}
	for _, k := range []string{"esc", "f", "j", "k"} {
		d.key(k)
		if got := previewParityFlush(d, b, o); strings.Contains(got, "a=t,") {
			t.Fatalf("%s retransmitted pixels: %q", k, got)
		}
	}
	if _, identical := d.model.Update(tea.WindowSizeMsg{Width: 110, Height: 32}); identical != nil {
		t.Fatal("repeated identical size scheduled graphics work")
	}
}
func TestResizeSettleHiddenArtReuploadsOnReveal(t *testing.T) {
	d, b, o := resizeAuthorizationDriver(t)
	previewParityFlush(d, b, o)
	_, cmd := d.model.Update(tea.WindowSizeMsg{Width: 90, Height: 26})
	timer := resizeCommands(t, cmd)
	if got := previewParityFlush(d, b, o); strings.Contains(got, "a=t,") {
		t.Fatalf("hidden resize transmitted artwork: %q", got)
	}
	_, wake := d.model.Update(timer())
	if wake == nil {
		t.Fatal("settled resize did not wake renderer")
	}
	if got := previewParityFlush(d, b, o); strings.Contains(got, "a=t,") {
		t.Fatalf("settled hidden image transmitted artwork: %q", got)
	}
	d.key("esc")
	if got := previewParityFlush(d, b, o); strings.Count(got, "a=t,") != 1 || !strings.Contains(got, "a=p,i=") || !strings.Contains(got, "a=d,d=I") {
		t.Fatalf("revealed art did not restore pixels: %q", got)
	}
}
