package ui_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestColdSelectionKeepsPlacementUntilGetCompletes(t *testing.T) {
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
	h.s.set(swapNew, swapOutcome{result: swapReady(swapTrack(swapNew, "New CASE", "new-cover"), h.other, "BBBBBBBBBB"), entered: entered, release: release})
	h.d.key("down")
	h.entered(t, entered)
	pending := h.flush("pending\n")
	assertSwapFrame(t, pending, h.old)
	if strings.Contains(h.previewText(), "New CASE") || strings.Contains(pending, "a=t") || strings.Contains(pending, "a=d") {
		t.Fatalf("cold selection changed placement before Get: %q", pending)
	}
	close(release)
	h.wait(t, "New CASE")
	out := h.flush("ready\n")
	assertSwapOrder(t, out, h.old, h.other)
}
func assertSwapOrder(t *testing.T, out string, old, nextSnapshot []byte) {
	t.Helper()
	upload := strings.Index(out, fmt.Sprintf("a=t,f=100,q=2,i=%d,", ui.GraphicsPreviewID(nextSnapshot)))
	place := strings.Index(out, fmt.Sprintf("a=p,i=%d,", ui.GraphicsPreviewID(nextSnapshot)))
	detach := strings.Index(out, fmt.Sprintf("a=d,d=i,i=%d,p=1", ui.GraphicsPreviewID(old)))
	if upload < 0 || place <= upload || detach <= place {
		t.Fatalf("upload/placement/detach order: %q", out)
	}
}

func TestPendingPreviewSnapshotWaitsForArtworkUpdate(t *testing.T) {
	for _, kind := range []string{"component", "entity", "track component", "refreshing album"} {
		t.Run(kind, func(t *testing.T) {
			h := newSwapHarness(t)
			updated := make(chan struct{})
			track := swapTrack(swapNew, "New CASE", "new-cover")
			pending := swapReady(track, nil, "")
			pending.Updated = updated
			switch kind {
			case "component", "track component":
				pending.Artwork = &music.ArtworkComponent{State: music.Pending}
			case "entity":
				pending.State.State = music.Pending
			case "refreshing album":
				pending.State.State = music.Pending
				pending.Artwork = &music.ArtworkComponent{State: music.Unavailable}
			}
			h.s.set(swapNew, swapOutcome{result: pending})
			h.d.key("down")
			h.wait(t, "Old CASE")
			if h.s.count(swapNew) == 0 {
				t.Fatal("pending provider not consulted")
			}
			for _, redraw := range []string{"cursor\n", "\x1b[2Jclear\n", "\x1b[24;1Hmetadata\n"} {
				out := h.flush(redraw)
				assertSwapFrame(t, out, h.old)
				if strings.Contains(out, "a=d") || strings.Contains(out, "a=t") || strings.Contains(h.previewText(), "New CASE") {
					t.Fatalf("pending snapshot changed image or metadata: %q", out)
				}
			}
			h.s.set(swapNew, swapOutcome{result: swapReady(track, h.other, "BBBBBBBBBB")})
			close(updated)
			h.wait(t, "New CASE")
			out := h.flush("ready\n")
			assertSwapOrder(t, out, h.old, h.other)
		})
	}
}
func TestPendingPreviewTerminalResultClearsCover(t *testing.T) {
	for _, sameURL := range []bool{false, true} {
		for _, outcome := range []string{"missing", "unavailable", "error", "unsubscribed pending"} {
			t.Run(fmt.Sprintf("%s/cached-url=%t", outcome, sameURL), func(t *testing.T) {
				h := newSwapHarness(t)
				url := "new-cover"
				if sameURL {
					url = "old-cover"
				}
				track := swapTrack(swapNew, "New CASE", url)
				r := music.Result{Value: music.TrackDetails{Track: track}, State: music.ReadState{State: music.Ready}}
				var err error
				switch outcome {
				case "unavailable":
					r.Artwork = &music.ArtworkComponent{State: music.Unavailable}
				case "error":
					err = errors.New("artwork failed")
				case "unsubscribed pending":
					r.Artwork = &music.ArtworkComponent{State: music.Pending}
				}
				h.s.set(swapNew, swapOutcome{result: r, err: err})
				h.d.key("down")
				h.wait(t, "New CASE")
				out := h.flush("terminal\n")
				if !strings.Contains(out, fmt.Sprintf("a=d,d=i,i=%d,p=1", ui.GraphicsPreviewID(h.old))) || strings.Contains(out, "a=t") {
					t.Fatalf("terminal result did not detach old cover: %q", out)
				}
				for range 3 {
					h.d.pulse()
					if out := h.flush("terminal\n"); strings.Contains(out, "a=p,i=") || strings.Contains(out, "a=t") {
						t.Fatalf("terminal selection resurrected cover: %q", out)
					}
				}
				h.d.key("up")
				h.wait(t, "Old CASE")
				h.d.key("down")
				h.wait(t, "New CASE")
				// The native writer intentionally leaves its reserved image rectangle
				// blank. Exercise the separate text-only terminal fallback as well.
				text := newSwapHarnessMode(t, false)
				text.s.set(swapNew, swapOutcome{result: r, err: err})
				text.d.key("down")
				text.wait(t, "New CASE")
				text.waitRows(t, "no art")
				if view := text.d.view(); strings.Contains(view, "loading") || !strings.Contains(view, "no art") {
					t.Fatalf("terminal text fallback incorrect: %s", view)
				}
			})
		}
	}
}
func TestPendingPreviewVisibilityAndAccountGuards(t *testing.T) {
	for _, guard := range []string{"hidden", "overlay", "small", "logs", "no selection", "account"} {
		t.Run(guard, func(t *testing.T) {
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
			h.s.set(swapNew, swapOutcome{result: swapReady(swapTrack(swapNew, "New CASE", "new-cover"), h.other, "BBBBBBBBBB"), entered: entered, release: release})
			h.d.key("down")
			h.entered(t, entered)
			switch guard {
			case "hidden":
				h.d.key("v")
			case "overlay":
				h.d.key("f")
			case "small":
				h.d.resize(100, 19)
			case "logs":
				h.d.key("d")
			case "no selection":
				h.s.emptyCollection()
				h.d.key("l")
				h.d.pulse()
			case "account":
				h.s.setPlayback(music.Playback{Ready: true, Account: "other"})
				h.d.pulse()
			}
			out := h.flush("guard\n")
			if guard == "small" || guard == "hidden" || guard == "overlay" {
				if !strings.Contains(out, fmt.Sprintf("a=d,d=i,i=%d,p=1", ui.GraphicsPreviewID(h.old))) {
					t.Fatalf("guard did not detach cover: %q", out)
				}
			}
			close(release)
			h.d.pulse()
			if guard == "small" || guard == "hidden" || guard == "overlay" {
				if out = h.flush("stale\n"); strings.Contains(out, "a=p,i=") {
					t.Fatalf("guard restored stale placement: %q", out)
				}
			}
		})
	}
}
func TestPendingPreviewIgnoresSupersededSnapshots(t *testing.T) {
	for _, mismatch := range []string{"ref", "generation"} {
		t.Run(mismatch, func(t *testing.T) {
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
			h.s.set(swapNew, swapOutcome{result: swapReady(swapTrack(swapNew, "New CASE", "new-cover"), h.other, "BBBBBBBBBB"), entered: entered, release: release})
			h.d.key("down")
			h.entered(t, entered)
			h.d.key("up")
			if mismatch == "generation" {
				h.d.key("down")
				h.d.key("up")
			}
			close(release)
			h.wait(t, "Old CASE")
			out := h.flush("stale\n")
			assertSwapFrame(t, out, h.old)
			if strings.Contains(h.previewText(), "New CASE") || strings.Contains(out, "a=d") {
				t.Fatalf("superseded Get changed current preview: %q", out)
			}
		})
	}
}
func TestPendingPreviewMetadataOnlyResultPreservesArtwork(t *testing.T) {
	h := newSwapHarness(t)
	h.d.key("v")
	before := h.flush("hidden\n")
	h.d.pulse()
	h.d.key("v")
	h.wait(t, "Old CASE")
	out := h.flush("restored\n")
	assertSwapFrame(t, out, h.old)
	if strings.Contains(before, "a=t") || strings.Contains(out, "a=t") {
		t.Fatalf("metadata-only read discarded cached artwork: %q / %q", before, out)
	}
}
