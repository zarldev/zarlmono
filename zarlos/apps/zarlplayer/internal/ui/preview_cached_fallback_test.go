package ui_test

import (
	"strings"
	"testing"
)

func TestPreviewCachedFallbackBeforeTick(t *testing.T) {
	h := newSwapHarness(t)
	h.d.key("down")
	h.wait(t, "New CASE")
	h.flush("first B\n")
	h.d.key("up")
	h.wait(t, "Old CASE")
	h.d.key("down") // cached B must be available before another loader tick
	for range 2 {
		view := h.previewText()
		if !strings.Contains(view, "New CASE") || strings.Contains(view, "Old CASE") || strings.Contains(view, "loading") {
			t.Fatalf("cached cover and metadata did not render immediately: %s", view)
		}
	}
	out := h.flush("cached\n")
	assertSwapFrame(t, out, h.other)
	if strings.Contains(out, "a=t") {
		t.Fatalf("cached selection retransmitted image: %q", out)
	}
}

func TestColdSelectionFallbackKeepsHeldCover(t *testing.T) {
	h := newSwapHarness(t)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	track := swapTrack(swapNew, "Cold title", "cold-cover")
	h.s.set(swapNew, swapOutcome{result: swapReady(track, h.other, "BBBBBBBBBB"), entered: entered, release: release})
	h.d.key("down")
	h.entered(t, entered)
	view := h.previewText()
	if !strings.Contains(view, "Old CASE") || strings.Contains(view, "Cold title") || strings.Contains(view, "loading") {
		t.Fatalf("cold selection lost retained cover: %s", view)
	}
	out := h.flush("pending\n")
	assertSwapFrame(t, out, h.old)
	close(release)
	h.wait(t, "Cold title")
	out = h.flush("ready\n")
	assertSwapFrame(t, out, h.other)
	if !strings.Contains(out, "a=t") {
		t.Fatalf("cold cover not uploaded: %q", out)
	}
}
