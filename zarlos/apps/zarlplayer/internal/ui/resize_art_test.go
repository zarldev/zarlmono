package ui_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

func resizeOutput(t *testing.T) (*ui.GraphicsOutput, func(string) string) {
	t.Helper()
	var b bytes.Buffer
	o := ui.NewGraphicsOutput(&b)
	return o, func(text string) string {
		t.Helper()
		b.Reset()
		if _, err := o.WriteString(text); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
}

func resizePublish(o *ui.GraphicsOutput, png []byte, x, y, cols, rows int, depth int) {
	id := termimage.ID(png)
	o.Publish(termimage.Frame(x, y, cols, rows, png, id), termimage.Placement(x, y, cols, rows, id, depth), "art")
}

func resizeUpload(s string) bool { return strings.Contains(s, "a=T,") || strings.Contains(s, "a=t,") }

func TestResizeArtReuploadsPixelsOnce(t *testing.T) {
	o, write := resizeOutput(t)
	png := []byte("resize pixel bytes")
	id := termimage.ID(png)
	resizePublish(o, png, 1, 2, 8, 4, 0)
	if got := write("\x1b[?1049hfirst"); !strings.Contains(got, base64.StdEncoding.EncodeToString(png)) || !strings.Contains(got, "c=8,r=4") || strings.Count(got, "a=t,") != 1 {
		t.Fatalf("initial upload missing: %q", got)
	}
	resizePublish(o, png, 2, 3, 9, 5, 0)
	if got := write("navigation\n"); !strings.Contains(got, "a=p") || resizeUpload(got) {
		t.Fatalf("geometry-only change should place, not upload: %q", got)
	}
	o.Invalidate()
	resizePublish(o, png, 4, 5, 12, 7, 0)
	got := write("resized")
	if strings.Count(got, "a=t,") != 1 || !strings.Contains(got, base64.StdEncoding.EncodeToString(png)) || !strings.Contains(got, "c=12,r=7") || !strings.Contains(got, fmt.Sprintf("a=d,d=I,i=%d", id)) {
		t.Fatalf("resize must replace owned pixels at new geometry: %q", got)
	}
	if got := write("next\n"); resizeUpload(got) || !strings.Contains(got, "a=p") {
		t.Fatalf("subsequent navigation should only re-place: %q", got)
	}
}

func TestResizeArtHiddenAndRepeatedResizes(t *testing.T) {
	o, write := resizeOutput(t)
	a, b := []byte("image a"), []byte("image b")
	resizePublish(o, a, 0, 0, 4, 4, 0)
	write("\x1b[?1049h")
	o.Publish("", "", "overlay")
	if got := write("overlay"); strings.Contains(got, "d=A") || strings.Contains(got, "d=I") {
		t.Fatalf("hidden image discarded pixels: %q", got)
	}
	o.Invalidate()
	o.Invalidate()
	if got := write("still hidden"); resizeUpload(got) || strings.Contains(got, "d=A") || strings.Contains(got, "d=I") {
		t.Fatalf("hidden resize changed pixels: %q", got)
	}
	resizePublish(o, a, 0, 0, 6, 5, 0)
	if got := write("reveal"); strings.Count(got, "a=t,") != 1 || !strings.Contains(got, "c=6,r=5") || !strings.Contains(got, base64.StdEncoding.EncodeToString(a)) || !strings.Contains(got, fmt.Sprintf("a=d,d=I,i=%d", termimage.ID(a))) {
		t.Fatalf("reveal after resize: %q", got)
	}
	for i := range 3 {
		o.Invalidate()
		resizePublish(o, a, 0, 0, 7+i, 6+i, 0)
		got := write("resize")
		if strings.Count(got, "a=t,") != 1 || strings.Count(got, "a=d,d=I") != 1 || !strings.Contains(got, fmt.Sprintf("c=%d,r=%d", 7+i, 6+i)) || !strings.Contains(got, base64.StdEncoding.EncodeToString(a)) {
			t.Fatalf("resize %d must replace one owned image: %q", i, got)
		}
		if got := write("navigation"); resizeUpload(got) {
			t.Fatalf("resize %d left stale invalidation: %q", i, got)
		}
	}
	resizePublish(o, b, 0, 0, 9, 8, 0)
	if got := write("replace"); strings.Count(got, "a=d,d=I") != 1 || !strings.Contains(got, fmt.Sprintf("a=d,d=I,i=%d", termimage.ID(a))) || strings.Count(got, "a=t,") != 1 || strings.Index(got, "a=p,i=") > strings.Index(got, "a=d,d=I") {
		t.Fatalf("replacement ownership: %q", got)
	}
	if got := write("\x1b[?1049l"); !strings.Contains(got, fmt.Sprintf("a=d,d=I,i=%d", termimage.ID(b))) || strings.Index(got, "a=d,d=I") > strings.Index(got, "\x1b[?1049l") {
		t.Fatalf("exit cleanup: %q", got)
	}
}

func TestFullscreenDepthAndResize(t *testing.T) {
	o, write := resizeOutput(t)
	png := []byte("depth pixel bytes")
	publish := func(depth, cols, rows int) { resizePublish(o, png, 0, 0, cols, rows, depth) }
	publish(-1, 40, 20)
	if got := write("\x1b[?1049h"); !resizeUpload(got) || !strings.Contains(got, "a=p,i=") || !strings.Contains(got, ",z=-1,") {
		t.Fatalf("fullscreen first depth: %q", got)
	}
	if got := write("navigation\n"); !strings.Contains(got, ",z=-1,") || resizeUpload(got) {
		t.Fatalf("fullscreen reuse depth: %q", got)
	}
	publish(0, 40, 20)
	if got := write("normal"); !strings.Contains(got, "a=p,i=") || strings.Contains(got, ",z=-1,") || resizeUpload(got) {
		t.Fatalf("normal mode depth: %q", got)
	}
	publish(-1, 40, 20)
	o.Invalidate()
	if got := write("resize"); strings.Count(got, "a=t,") != 1 || !strings.Contains(got, ",z=-1,") || !strings.Contains(got, "c=40,r=20") || !strings.Contains(got, "a=d,d=I") {
		t.Fatalf("fullscreen resize: %q", got)
	}
	if got := write("next\n"); !strings.Contains(got, ",z=-1,") || resizeUpload(got) {
		t.Fatalf("fullscreen resized reuse: %q", got)
	}
	if got := write("\x1b[?1049l"); !strings.Contains(got, fmt.Sprintf("a=d,d=I,i=%d", termimage.ID(png))) {
		t.Fatalf("depth altered image ownership: %q", got)
	}
}
