package ui_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func previewPair(o *imageOutput, main, preview []byte, x, cols int) {
	o.publishImages(kittyFrame(1, 1, 7, 5, main), kittyPlacement(1, 1, 7, 5, main), kittyPreviewFrame(x, 3, cols, 6, preview), kittyPreviewPlacement(x, 3, cols, 6, preview), "text")
}

func TestNativePreviewIndependentAndReuse(t *testing.T) {
	o, write := nativeArtOutput(t)
	main, a, b := []byte("same full PNG"), []byte("same full PNG"), []byte("different full PNG")
	previewPair(o, main, a, 20, 15)
	first := write("\x1b[?1049h")
	if kittyImageID(main) == kittyPreviewID(a) || strings.Count(first, "a=t,") != 2 || strings.Count(first, "a=p,") != 2 || strings.Count(first, base64.StdEncoding.EncodeToString(a)) != 2 || !strings.Contains(first, "c=15,r=6") {
		t.Fatalf("independent full uploads: %q", first)
	}
	previewPair(o, main, b, 21, 14)
	second := write("B")
	if strings.Count(second, "a=t,") != 1 || strings.Count(second, "a=p,") != 1 || !strings.Contains(second, fmt.Sprintf("a=d,d=i,i=%d", kittyPreviewID(a))) || strings.Contains(second, fmt.Sprintf("a=d,d=I,i=%d", kittyImageID(main))) {
		t.Fatalf("preview replace touched main: %q", second)
	}
	if upload, place, detach := strings.Index(second, "a=t,"), strings.Index(second, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(b))), strings.Index(second, fmt.Sprintf("a=d,d=i,i=%d", kittyPreviewID(a))); upload < 0 || place < upload || detach < place {
		t.Fatalf("preview must be placed before detaching old: %q", second)
	}
	previewPair(o, main, a, 22, 13)
	third := write("A")
	if hasNativeUpload(third) || !strings.Contains(third, fmt.Sprintf("a=p,i=%d", kittyPreviewID(a))) || strings.Contains(third, "d=A") || strings.Contains(third, "d=I") {
		t.Fatalf("cached revisit: %q", third)
	}
	o.publishImages(kittyFrame(1, 1, 7, 5, main), kittyPlacement(1, 1, 7, 5, main), "", "", "overlay")
	if hidden := write("overlay"); !strings.Contains(hidden, fmt.Sprintf("d=i,i=%d", kittyPreviewID(a))) || strings.Contains(hidden, "d=A") || strings.Contains(hidden, "d=I") {
		t.Fatalf("hide discarded pixels: %q", hidden)
	}
	previewPair(o, main, a, 22, 13)
	if shown := write("reveal"); hasNativeUpload(shown) || !strings.Contains(shown, fmt.Sprintf("a=p,i=%d", kittyPreviewID(a))) {
		t.Fatalf("reveal retransmitted: %q", shown)
	}
	exit := write("\x1b[?1049l")
	for _, id := range []uint32{kittyImageID(main), kittyPreviewID(a), kittyPreviewID(b)} {
		cmd := fmt.Sprintf("a=d,d=I,i=%d", id)
		if !strings.Contains(exit, cmd) || strings.Index(exit, cmd) > strings.Index(exit, "\x1b[?1049l") {
			t.Fatalf("exit did not free %d before leave: %q", id, exit)
		}
	}
}

func TestNativePreviewResizeInvalidatesBoth(t *testing.T) {
	o, write := nativeArtOutput(t)
	main, a, b := []byte("header"), []byte("preview A"), []byte("preview B")
	previewPair(o, main, a, 10, 9)
	write("\x1b[?1049h")
	previewPair(o, main, b, 10, 9)
	write("B")
	o.invalidate()
	o.publishImages(kittyFrame(2, 2, 11, 8, main), kittyPlacement(2, 2, 11, 8, main), kittyPreviewFrame(15, 4, 17, 10, b), kittyPreviewPlacement(15, 4, 17, 10, b), "resized")
	resized := write("resize")
	if strings.Count(resized, "a=t,") != 2 || strings.Count(resized, "a=p,") != 2 || !strings.Contains(resized, "c=11,r=8") || !strings.Contains(resized, "c=17,r=10") {
		t.Fatalf("resize uploads both at new dimensions: %q", resized)
	}
	previewPair(o, main, a, 10, 9)
	if nav := write("nav"); strings.Count(nav, "a=t,") != 1 || !strings.Contains(nav, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(a))) || strings.Contains(nav, fmt.Sprintf("a=d,d=I,i=%d", kittyImageID(main))) {
		t.Fatalf("old preview pixels survived resize: %q", nav)
	}
	if next := write("next\n"); hasNativeUpload(next) {
		t.Fatalf("navigation retransmitted: %q", next)
	}
}

func TestNativePreviewLRUAndByteBudget(t *testing.T) {
	for _, tc := range []struct {
		name  string
		size  int
		count int
	}{{"count", 12, 9}, {"bytes", 3 << 20, 6}} {
		t.Run(tc.name, func(t *testing.T) {
			o, write := nativeArtOutput(t)
			main := []byte("main")
			ids := make([]uint32, tc.count)
			for i := range ids {
				data := bytes.Repeat([]byte{byte(i + 1)}, tc.size)
				ids[i] = kittyPreviewID(data)
				previewPair(o, main, data, 10, 8)
				prefix := "next"
				if i == 0 {
					prefix = "\x1b[?1049h"
				}
				out := write(prefix)
				if strings.Count(out, "a=t,") != 1+map[bool]int{true: 1, false: 0}[i == 0] {
					t.Fatalf("upload %d: %d", i, strings.Count(out, "a=t,"))
				}
				if place := strings.Index(out, fmt.Sprintf("a=p,i=%d,", ids[i])); place < strings.Index(out, "a=t,") {
					t.Fatalf("preview %d placed before upload", i)
				}
				if i == tc.count-1 {
					if !strings.Contains(out, fmt.Sprintf("a=d,d=I,i=%d", ids[0])) || strings.Contains(out, fmt.Sprintf("a=d,d=I,i=%d", kittyImageID(main))) {
						t.Fatalf("wrong eviction: %q", out[:min(len(out), 500)])
					}
				}
			}
			data := bytes.Repeat([]byte{1}, tc.size)
			previewPair(o, main, data, 10, 8)
			if out := write("revisit"); strings.Count(out, "a=t,") != 1 {
				t.Fatalf("evicted image was reused: %q", out[:min(len(out), 500)])
			}
		})
	}
}

func TestNativePreviewResetAndRecentUse(t *testing.T) {
	o, write := nativeArtOutput(t)
	main := []byte("header")
	previews := make([][]byte, 8)
	for i := range previews {
		previews[i] = []byte(fmt.Sprintf("preview-%d", i))
		previewPair(o, main, previews[i], 12, 8)
		text := "next"
		if i == 0 {
			text = "\x1b[?1049h"
		}
		write(text)
	}
	previewPair(o, main, previews[0], 12, 8)
	if out := write("recent"); hasNativeUpload(out) {
		t.Fatalf("LRU touch uploaded again: %q", out)
	}
	ninth := []byte("ninth")
	previewPair(o, main, ninth, 12, 8)
	if out := write("ninth"); !strings.Contains(out, fmt.Sprintf("d=I,i=%d", kittyPreviewID(previews[1]))) || strings.Contains(out, fmt.Sprintf("d=I,i=%d", kittyPreviewID(previews[0]))) {
		t.Fatalf("evicted recently used pixels: %q", out)
	}
	reset := write("\x1bc")
	if strings.Count(reset, "a=t,") != 2 {
		t.Fatalf("RIS retained old pixels: %q", reset)
	}
	previewPair(o, main, previews[0], 12, 8)
	if out := write("again"); strings.Count(out, "a=t,") != 1 {
		t.Fatalf("RIS reused stale pixels: %q", out)
	}
}
