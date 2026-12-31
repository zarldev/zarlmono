package ui_test

import (
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// Compare the installed painter to the stock control, not just the cached
// bitmap. These are display copies, as supplied by FluidUI during a frame.
func TestIconActionPresentation(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, sessionModel{}))
	for _, tc := range []struct {
		name, id string
		glyph    lucide.Icon
		variant  f.Variant
		state    f.State
	}{
		{"copy", "copy-selection", lucide.Copy, f.Ghost, f.State{Hovered: true}},
		{"confirmation", "copy-selection", lucide.Check, f.Ghost, f.State{Focused: true}},
		{"disabled", "attach-image", lucide.ImagePlus, f.Ghost, f.State{Disabled: true}},
		{"notification", "attention-alerts", lucide.Bell, f.Secondary, f.State{}},
		{"checked", "reorder-sessions", lucide.ArrowUpDown, f.Ghost, f.State{Checked: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, ok := s.v.UI.Lookup(tc.id)
			if !ok || w.PaintControl == nil {
				t.Fatalf("missing control %s", tc.id)
			}
			cached := *w
			cached.Bounds = f.Rect{X: 8, Y: 8.5, W: 32, H: 32}
			cached.Icons.Leading, cached.Variant = tc.glyph, tc.variant
			stock := cached
			if stock.Kind == f.ToggleKind {
				stock.PaintControl = f.NewToggle("reference", f.ToggleProps{IconOnly: true, Icons: stock.Icons}).Widget.PaintControl
			} else {
				stock.PaintControl = f.NewButton("reference", f.ButtonProps{IconOnly: true, Icons: stock.Icons}).Widget.PaintControl
			}
			draw := func(button f.Widget) []byte {
				r, err := f.NewRenderer(48, 48, 1, s.v.Theme)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				if !button.PaintControl(r, &button, f.ControlState{State: tc.state}) {
					t.Fatal("control did not paint")
				}
				return r.Image().Pix
			}
			got, want := draw(cached), draw(stock)
			for i := range want {
				if diff := int(got[i]) - int(want[i]); diff < -2 || diff > 2 {
					t.Fatalf("%s differs from reference at byte %d: %d vs %d", tc.id, i, got[i], want[i])
				}
			}
		})
	}
}
