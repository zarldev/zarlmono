package ui_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestSelectionFirstUploadPrecedesVisibleSwap(t *testing.T) {
	o, write := nativeArtOutput(t)
	main, a, b := []byte("playing-cover"), []byte("selection-a"), bytes.Repeat([]byte("selection-b"), 1000)
	previewPair(o, main, a, 20, 10)
	write("\x1b[?1049h")
	previewPair(o, main, b, 20, 10)
	out := write("selection diff")
	newID := kittyPreviewID(b)
	begin := strings.Index(out, fmt.Sprintf("a=t,f=100,q=2,i=%d,", newID))
	place := strings.Index(out, fmt.Sprintf("a=p,i=%d,", newID))
	detach := strings.Index(out, fmt.Sprintf("a=d,d=i,i=%d,p=1", kittyPreviewID(a)))
	if begin < 0 || place <= begin || detach <= place {
		t.Fatalf("new image must transmit, place, then detach old: %q", out[:min(len(out), 400)])
	}
	lastChunk := strings.LastIndex(out[:place], "\x1b_Gm=0;")
	if lastChunk < begin {
		t.Fatal("new placement was sent before the final image-data chunk")
	}
	if strings.Contains(out, "a=T") || strings.Contains(out, fmt.Sprintf("a=d,d=I,i=%d", kittyImageID(main))) || strings.Contains(out, fmt.Sprintf("a=d,d=i,i=%d,p=1", kittyImageID(main))) {
		t.Fatal("first selection swap retransmitted or removed unrelated visible artwork")
	}
	previewPair(o, main, a, 20, 10)
	if revisit := write("cached revisit"); strings.Contains(revisit, "a=t") || strings.Contains(revisit, "a=T") || !strings.Contains(revisit, fmt.Sprintf("a=p,i=%d,", kittyPreviewID(a))) {
		t.Fatal("cached revisit did not use placement-only reuse")
	}
}

func TestMainNewCoverUploadPrecedesFreeingOldPixels(t *testing.T) {
	o, write := nativeArtOutput(t)
	a, b, selected := []byte("playing-a"), []byte("playing-b"), []byte("selected")
	previewPair(o, a, selected, 20, 10)
	write("\x1b[?1049h")
	previewPair(o, b, selected, 20, 10)
	out := write("track changed")
	upload := strings.Index(out, fmt.Sprintf("a=t,f=100,q=2,i=%d,", kittyImageID(b)))
	place := strings.Index(out, fmt.Sprintf("a=p,i=%d,", kittyImageID(b)))
	free := strings.Index(out, fmt.Sprintf("a=d,d=I,i=%d", kittyImageID(a)))
	if upload < 0 || place <= upload || free <= place {
		t.Fatalf("main cover removed before replacement was available: %q", out)
	}
	if strings.Contains(out, fmt.Sprintf("a=d,d=i,i=%d,p=1", kittyPreviewID(selected))) || strings.Contains(out, fmt.Sprintf("a=d,d=I,i=%d", kittyPreviewID(selected))) {
		t.Fatal("main swap affected selection placement")
	}
}
