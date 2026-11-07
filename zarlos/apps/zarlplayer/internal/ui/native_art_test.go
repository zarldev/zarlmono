package ui_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	ui "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

var (
	kittyFrame            = ui.GraphicsFrame
	kittyPlacement        = ui.GraphicsPlacement
	kittyImageID          = ui.GraphicsImageID
	kittyPreviewID        = ui.GraphicsPreviewID
	kittyPreviewFrame     = ui.GraphicsPreviewFrame
	kittyPreviewPlacement = ui.GraphicsPreviewPlacement
	kittyTransmission     = ui.GraphicsTransmission
)

type imageOutput struct{ *ui.GraphicsOutput }

func (o *imageOutput) publish(frame, placement, text string) { o.Publish(frame, placement, text) }
func (o *imageOutput) publishImages(a, b, c, d, text string) { o.PublishImages(a, b, c, d, text) }
func (o *imageOutput) invalidate()                           { o.Invalidate() }

func nativeArtOutput(t *testing.T) (*imageOutput, func(string) string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "kitty-output")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	o := &imageOutput{ui.NewGraphicsOutput(f)}
	var offset int64
	write := func(s string) string {
		t.Helper()
		if n, err := o.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("Write(%q): %d, %v", s, n, err)
		}
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		part := string(data[offset:])
		offset = int64(len(data))
		return part
	}
	return o, write
}

func TestNativeArtNavigationReusesPixels(t *testing.T) {
	o, write := nativeArtOutput(t)
	data := []byte("pixel data")
	frame, placement := kittyFrame(2, 3, 8, 4, data), kittyPlacement(2, 3, 8, 4, data)
	id := kittyImageID(data)
	if id == 0 || !strings.Contains(frame, fmt.Sprintf("i=%d,p=1", id)) || !strings.Contains(placement, fmt.Sprintf("a=p,i=%d,p=1", id)) {
		t.Fatal("upload and placement must share a nonzero content ID and placement 1")
	}
	o.publish(frame, placement, "first")
	first := write("\x1b[?1049hfirst\n")
	if !strings.Contains(first, kittyTransmission(frame)+placement) {
		t.Fatal("first image was not uploaded and placed")
	}
	for _, text := range []string{"\x1b[12;1Hnext\n", "\x1b[13;1Hanother\n", "\x1b[2Jclear"} {
		out := write(text)
		if !strings.Contains(out, placement) || hasNativeUpload(out) || strings.Contains(out, "a=d") {
			t.Fatalf("navigation must only reassert placement: %q", out)
		}
	}
	if out := write("\x1b[8;30;80t"); hasNativeUpload(out) || strings.Contains(out, "a=d") {
		t.Fatalf("window operation retransmitted pixels: %q", out)
	}
	moved := kittyPlacement(4, 5, 9, 5, data)
	o.publish(kittyFrame(4, 5, 9, 5, data), moved, "resize")
	out := write("resize")
	if !strings.Contains(out, moved) || hasNativeUpload(out) || strings.Contains(out, "a=d") {
		t.Fatalf("geometry change retransmitted pixels: %q", out)
	}
}

func TestNativeArtHideReplaceAndExit(t *testing.T) {
	o, write := nativeArtOutput(t)
	a, b := []byte("first"), []byte("second")
	o.publish(kittyFrame(0, 0, 4, 4, a), kittyPlacement(0, 0, 4, 4, a), "")
	write("\x1b[?1049h")
	o.publish("", "", "overlay")
	hidden := write("overlay")
	if !strings.Contains(hidden, fmt.Sprintf("a=d,d=i,i=%d,p=1", kittyImageID(a))) || strings.Contains(hidden, "d=A") || strings.Contains(hidden, "d=I") {
		t.Fatalf("hide must delete placement only: %q", hidden)
	}
	o.publish(kittyFrame(0, 0, 4, 4, a), kittyPlacement(0, 0, 4, 4, a), "")
	shown := write("reshow")
	if !strings.Contains(shown, "a=p") || hasNativeUpload(shown) {
		t.Fatalf("reshow must reuse stored pixels: %q", shown)
	}
	o.publish(kittyFrame(0, 0, 4, 4, b), kittyPlacement(0, 0, 4, 4, b), "")
	replaced := write("new image")
	if upload, place, free := strings.Index(replaced, "a=t,"), strings.Index(replaced, fmt.Sprintf("a=p,i=%d,", kittyImageID(b))), strings.Index(replaced, fmt.Sprintf("a=d,d=I,i=%d", kittyImageID(a))); upload < 0 || place < upload || free < place {
		t.Fatalf("replacement must upload and place before freeing old pixels: %q", replaced)
	}
	exit := write("\x1b[?1049l")
	if !strings.Contains(exit, fmt.Sprintf("a=d,d=I,i=%d", kittyImageID(b))) || strings.Index(exit, "a=d,d=I") > strings.Index(exit, "\x1b[?1049l") {
		t.Fatalf("exit must free pixels before leaving alt screen: %q", exit)
	}
	reentry := write("\x1b[?1049h")
	if !strings.Contains(reentry, "a=t,") || !strings.Contains(reentry, "a=p,") {
		t.Fatalf("alt reentry must reupload and place: %q", reentry)
	}
	reset := write("\x1bc")
	if !strings.Contains(reset, "a=t,") || !strings.Contains(reset, "a=p,") {
		t.Fatalf("RIS must reupload and place: %q", reset)
	}
}

func hasNativeUpload(stream string) bool {
	return strings.Contains(stream, "a=t,") || strings.Contains(stream, "a=T,")
}
