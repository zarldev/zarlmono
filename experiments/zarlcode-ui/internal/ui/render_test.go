package ui_test

import (
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

// BenchmarkFramePrep measures update and layout only, not display timing.
func BenchmarkFramePrep(b *testing.B) {
	for _, history := range []int{0, 2500} {
		b.Run(strconv.Itoa(history), func(b *testing.B) {
			now := time.Unix(0, 0)
			v, err := ui.NewView(history, 1000, true, "", func() time.Time { return now })
			if err != nil {
				b.Fatal(err)
			}
			r, err := f.NewRenderer(1280, 830, 1, v.Theme)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(r.Close)
			b.Cleanup(v.UI.Close)
			v.UI.MeasureWidget = r.MeasureWidget
			frame := func() {
				now = now.Add(40 * time.Millisecond)
				v.Update()
				v.UI.Flush()
				v.UI.Update(time.Duration(now.UnixNano()))
				if err := v.UI.Layout(f.Rect{W: 1280, H: 830}); err != nil {
					b.Fatal(err)
				}
			}
			for range 32 {
				frame()
			}
			b.ReportAllocs()
			for b.Loop() {
				if v.NextUpdate() < 0 {
					b.StopTimer()
					box, _ := v.UI.Bounds("toggle")
					v.UI.PointerDown(box.X+10, box.Y+10)
					v.UI.PointerUp(box.X+10, box.Y+10)
					for range 32 {
						frame()
					}
					if v.NextUpdate() < 0 {
						b.Fatal("replay did not restart")
					}
					b.StartTimer()
				}
				frame()
			}
		})
	}
}

// Capture only synthetic content via the reference renderer, never the desktop.
func TestRenderStates(t *testing.T) {
	now := time.Unix(100, 0)
	v, err := ui.NewView(0, 1000, true, "", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.NewRenderer(1280, 830, 1, v.Theme)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	t.Cleanup(v.UI.Close)
	v.UI.MeasureWidget = r.MeasureWidget
	viewport := f.Rect{W: 1280, H: 830}
	layout := func() {
		t.Helper()
		v.UI.Flush()
		v.UI.Update(now.Sub(time.Unix(100, 0)))
		if err := v.UI.Layout(viewport); err != nil {
			t.Fatal(err)
		}
	}
	capture := func(name string) {
		t.Helper()
		v.UI.DrawViewport(r, viewport)
		if dir := os.Getenv("ZARLCODE_PREVIEW_DIR"); dir != "" {
			file, err := os.Create(filepath.Join(dir, name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := png.Encode(file, r.Image()); err != nil {
				t.Fatal(err)
			}
		}
	}
	layout()
	capture("quiet")
	for range 40 {
		now = now.Add(40 * time.Millisecond)
		v.Update()
		layout()
	}
	for _, w := range v.UI.Inspect() {
		if w.Text == "inspect first failure" {
			b, _ := v.UI.Bounds(w.ID)
			v.UI.PointerDown(b.X+20, b.Y+15)
			v.UI.PointerUp(b.X+20, b.Y+15)
		}
	}
	layout()
	capture("busy")
}
