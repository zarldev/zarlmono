package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPreviewPresentationKeepsMetadataAndClockWithCover(t *testing.T) {
	for _, native := range []bool{false, true} {
		name := "fallback"
		if native {
			name = "native"
		}
		t.Run(name, func(t *testing.T) {
			h := newSwapHarnessMode(t, native)
			entered := make(chan struct{}, 1)
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			track := swapTrack(swapNew, "New title", "new-cover")
			track.DurationMS = 125000
			h.s.set(swapNew, swapOutcome{result: swapReady(track, h.other, "BBBBBBBBBB"), entered: entered, release: release})
			h.d.key("down")
			h.entered(t, entered)
			for range 2 {
				view := h.previewText()
				for _, part := range []string{"Old CASE", "Old CASE artist", "Old CASE album", "Old CASE label", "2001", "1:05"} {
					if !strings.Contains(view, part) {
						t.Fatalf("held cover lost %q: %s", part, view)
					}
				}
				if strings.Contains(view, "New title") || strings.Contains(view, "2:05") {
					t.Fatalf("new metadata paired with old cover: %s", view)
				}
				if native {
					out := h.flush("pending\n")
					assertSwapFrame(t, out, h.old)
					if strings.Contains(out, "a=d") || strings.Contains(out, "a=t") {
						t.Fatalf("pending changed native cover: %q", out)
					}
				}
			}
			close(release)
			h.wait(t, "New title")
			if view := h.previewText(); !strings.Contains(view, "2:05") || strings.Contains(view, "Old CASE artist") {
				t.Fatalf("ready metadata did not swap with cover: %s", view)
			}
			if native {
				out := h.flush("ready\n")
				assertSwapOrder(t, out, h.old, h.other)
			}
		})
	}
}
func TestPreviewPresentationSharedCoverAndAccountIsolation(t *testing.T) {
	h := newSwapHarness(t)
	track := swapTrack(swapNew, "New CASE", "old-cover")
	h.s.set(swapNew, swapOutcome{result: swapReady(track, h.old, "AAAAAAAAAA")})
	h.d.key("down")
	h.wait(t, "New CASE")
	out := h.flush("shared\n")
	assertSwapFrame(t, out, h.old)
	if strings.Contains(out, "a=t") {
		t.Fatalf("same URL retransmitted cover: %q", out)
	}
	h.d.key("up")
	h.wait(t, "Old CASE")
	h.s.set(swapNew, swapOutcome{result: music.Result{Value: music.TrackDetails{Track: swapTrack(swapNew, "New CASE", "new-cover")}, State: music.ReadState{State: music.Ready}}})
	h.d.key("down")
	h.wait(t, "New CASE")
	if strings.Contains(h.previewText(), "Old CASE artist") {
		t.Fatalf("terminal selection leaked old metadata: %s", h.d.view())
	}
}
