package ui_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Verify the wire ordering, not merely that View chose a matching pair. Long
// uploads must leave the old pair alone; a renderer-owned sync end must not
// flush new text before post-clear placements have been restored.
func TestNativePreviewPresentationTransaction(t *testing.T) {
	for _, redraw := range []string{"", "\x1b[2J", "\n"} {
		t.Run(fmt.Sprintf("redraw=%q", redraw), func(t *testing.T) {
			o, write := nativeArtOutput(t)
			main, a := []byte("main"), []byte("cover-a")
			b := bytes.Repeat([]byte("cover-b"), 2000)
			state := newGraphicsState()
			previewPair(o, main, a, 20, 10)
			state.apply(t, write("\x1b[?1049h"))
			previewPair(o, main, b, 20, 10)
			const metadata = "NEW SELECTION METADATA"
			out := write(ansi.SetModeSynchronizedOutput + redraw + metadata + ansi.ResetModeSynchronizedOutput)
			upload := strings.Index(out, fmt.Sprintf("a=t,f=100,q=2,i=%d,", kittyPreviewID(b)))
			begin := strings.Index(out, ansi.SetModeSynchronizedOutput)
			place := strings.Index(out, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(b)))
			text := strings.Index(out, metadata)
			end := strings.Index(out, ansi.ResetModeSynchronizedOutput)
			if upload < 0 || begin <= upload || place <= begin || text <= place || end <= text {
				t.Fatalf("want upload -> sync -> placement -> metadata -> sync end: %d %d %d %d %d", upload, begin, place, text, end)
			}
			if strings.Count(out, ansi.SetModeSynchronizedOutput) != 1 || strings.Count(out, ansi.ResetModeSynchronizedOutput) != 1 {
				t.Fatal("nested renderer sync split the presentation transaction")
			}
			state.apply(t, out[:begin])
			if !state.visible(kittyPreviewID(a)) || state.visible(kittyPreviewID(b)) {
				t.Fatal("upload changed the old pair before the presentation transaction")
			}
			state.apply(t, out[begin:text])
			if !state.visible(kittyPreviewID(b)) || state.visible(kittyPreviewID(a)) || !state.visible(kittyImageID(main)) {
				t.Fatal("metadata arrived before its cover replaced the old one")
			}
			if redraw != "" {
				reassert := strings.LastIndex(out, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(b)))
				if reassert <= text || reassert >= end {
					t.Fatal("text clearing was not repaired before the transaction ended")
				}
			}

			// Cache hits must still place before metadata, with no retransmit.
			previewPair(o, main, a, 20, 10)
			out = write("CACHED METADATA")
			cachedPlace := strings.Index(out, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(a)))
			if hasNativeUpload(out) || cachedPlace < 0 || cachedPlace >= strings.Index(out, "CACHED METADATA") {
				t.Fatal("cached cover did not precede metadata without an upload")
			}
			state.apply(t, out)
			// No-art and hide also retire the old placement before new text.
			o.publishImages(kittyFrame(1, 1, 7, 5, main), kittyPlacement(1, 1, 7, 5, main), "", "", "")
			out = write("NO ART METADATA")
			text = strings.Index(out, "NO ART METADATA")
			state.apply(t, out[:text])
			if state.visible(kittyPreviewID(a)) || !state.visible(kittyImageID(main)) {
				t.Fatal("no-art metadata retained the previous cover or removed the header")
			}
		})
	}
}

func TestNativePreviewTransactionEntryResetAndExit(t *testing.T) {
	for _, setup := range []string{"\x1b[?1049h", "\x1bc"} {
		t.Run(fmt.Sprintf("setup=%q", setup), func(t *testing.T) {
			o, write := nativeArtOutput(t)
			data := []byte("cover")
			previewPair(o, []byte("main"), data, 20, 10)
			if setup == "\x1bc" {
				write("\x1b[?1049h")
			}
			out := write(ansi.SetModeSynchronizedOutput + setup + "FIRST METADATA" + ansi.ResetModeSynchronizedOutput)
			upload := strings.Index(out, fmt.Sprintf("a=t,f=100,q=2,i=%d,", kittyPreviewID(data)))
			place := strings.Index(out, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(data)))
			text := strings.Index(out, "FIRST METADATA")
			if !strings.HasPrefix(out, setup) || upload < len(setup) || place <= upload || text <= place {
				t.Fatal("screen setup, cover, and initial metadata are out of order")
			}
			out = write("\x1b[?1049l")
			if !strings.HasSuffix(out, "\x1b[?1049l") || strings.Contains(out, ansi.SetModeSynchronizedOutput) || !strings.Contains(out, "a=d,d=I") {
				t.Fatal("exit did not clean up images before restoring the terminal")
			}
			if out := write("plain output"); out != "plain output" {
				t.Fatal("inactive output was modified")
			}
		})
	}
}

func TestNativePreviewResizePresentationTransaction(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprintf("same-cover=%v", same), func(t *testing.T) {
			o, write := nativeArtOutput(t)
			main, a := []byte("main"), []byte("cover-a")
			b := a
			if !same {
				b = bytes.Repeat([]byte("cover-b"), 2000)
			}
			state := newGraphicsState()
			previewPair(o, main, a, 20, 10)
			state.apply(t, write("\x1b[?1049h"))
			o.invalidate()
			previewPair(o, main, b, 24, 12)
			out := write(ansi.SetModeSynchronizedOutput + "\x1b[2JRESIZED METADATA" + ansi.ResetModeSynchronizedOutput)
			begin := strings.Index(out, ansi.SetModeSynchronizedOutput)
			remove := strings.Index(out, fmt.Sprintf("a=d,d=I,i=%d,", kittyPreviewID(a)))
			upload := strings.Index(out, fmt.Sprintf("a=t,f=100,q=2,i=%d,", kittyPreviewID(b)))
			place := strings.Index(out, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(b)))
			text := strings.Index(out, "RESIZED METADATA")
			end := strings.Index(out, ansi.ResetModeSynchronizedOutput)
			if begin < 0 || remove <= begin || upload <= remove || place <= upload || text <= place || end <= text {
				t.Fatalf("want sync -> delete -> upload -> placement -> metadata -> sync end: %d %d %d %d %d %d", begin, remove, upload, place, text, end)
			}
			if strings.Count(out, ansi.SetModeSynchronizedOutput) != 1 || strings.Count(out, ansi.ResetModeSynchronizedOutput) != 1 {
				t.Fatal("resize recovery split the presentation transaction")
			}
			state.apply(t, out[:begin])
			if !state.visible(kittyPreviewID(a)) {
				t.Fatal("resize removed surviving cover outside the transaction")
			}
			state.apply(t, out[begin:text])
			if !state.visible(kittyPreviewID(b)) {
				t.Fatal("replacement pixels missing before metadata")
			}
			state.apply(t, out[text:])
			if !state.visible(kittyPreviewID(b)) || !state.visible(kittyImageID(main)) {
				t.Fatal("resize did not retain replacement and main pixels")
			}
			if hasNativeUpload(write("next frame")) {
				t.Fatal("resize invalidation was not consumed")
			}
		})
	}
}
