package ui_test

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPreviewReusesCurrentPlaybackRendition(t *testing.T) {
	d, source, output, graphics, a, b := newRenditionDriver(t)
	// The playing snapshot and the row identify the same track, but the row
	// still points to an older small rendition. Wait for the header asset first.
	renditionWait(t, d, output, graphics, renditionPlacement(a, false))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		preview := renditionPreview(d)
		if strings.Contains(preview, "Canonical title") && strings.Contains(preview, "Canonical artist") &&
			strings.Contains(renditionFrame(d, output, graphics), renditionPlacement(a, true)) {
			break
		}
		runtime.Gosched()
	}
	preview := renditionPreview(d)
	if !strings.Contains(preview, "Canonical title") || !strings.Contains(preview, "Canonical artist") || strings.Contains(preview, "Older artist") {
		t.Fatalf("selected metadata did not use canonical track (other rows may retain their own metadata):\n%s", preview)
	}
	frame := renditionFrame(d, output, graphics)
	if !strings.Contains(frame, renditionPlacement(a, true)) || strings.Contains(frame, renditionPlacement(b, true)) {
		t.Fatalf("selected cover did not use canonical pixels: %q", frame)
	}
	if loads, artGets, trackGets := source.counts("A", renditionTrackA); loads != 1 || artGets != 1 || trackGets != 1 {
		t.Fatalf("header and selected preview must reuse one asset and one TRACK Get: loads=%d artwork Gets=%d track Gets=%d", loads, artGets, trackGets)
	}
	if loads, artGets, _ := source.counts("older-small-rendition", renditionTrackA); loads != 0 || artGets != 0 {
		t.Fatalf("older row rendition was loaded: loads=%d artwork Gets=%d", loads, artGets)
	}
	if loads, _, trackGets := source.counts("B", renditionTrackB); loads != 0 || trackGets != 0 {
		t.Fatalf("same-album track was fetched before selection: loads=%d track Gets=%d", loads, trackGets)
	}
	d.key("f")
	frame = renditionFrame(d, output, graphics)
	if !strings.Contains(frame, renditionPlacement(a, false)) {
		t.Fatalf("fullscreen did not reuse playing pixels: %q", frame)
	}
	if loads, _, trackGets := source.counts("A", renditionTrackA); loads != 1 || trackGets != 1 {
		t.Fatalf("fullscreen reloaded pixels or track: loads=%d track Gets=%d", loads, trackGets)
	}
	d.key("esc")
	d.key("down")
	renditionWait(t, d, output, graphics, renditionPlacement(b, true))
	if !strings.Contains(renditionPreview(d), "Other row") {
		t.Fatalf("other track preview missing: %s", renditionPreview(d))
	}
	if loads, _, _ := source.counts("B", renditionTrackB); loads != 1 {
		t.Fatalf("other track with same album did not load its own URL B: loads=%d", loads)
	}
	if _, _, trackGets := source.counts("B", renditionTrackB); trackGets != 1 {
		t.Fatalf("other track did not fetch its own details once: track Gets=%d", trackGets)
	}
}
