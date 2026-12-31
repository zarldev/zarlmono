package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

const (
	minZoom  = 80
	maxZoom  = 150
	zoomStep = 10
)

// Zoom changes text and control metrics. Keep the window at its native size:
// transforming the root would rasterize the whole UI into an intermediate texture.
type desktopZoom struct {
	percent       int
	factor        float64
	label         *f.Property[string]
	path          string
	base, applied float64
	width, height int
	relayout      func()
}

func newDesktopZoom(preferencePath string) desktopZoom {
	z := desktopZoom{percent: 100, factor: 1, label: f.NewProperty("100%")}
	if preferencePath != "" {
		z.path = filepath.Join(filepath.Dir(preferencePath), "ui-scale")
		data, err := os.ReadFile(z.path)
		if err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && n >= minZoom && n <= maxZoom && n%zoomStep == 0 {
				z.percent = n
			}
		}
	}
	return z
}

// The retained host owns the renderer and can replace it on a display change.
// Synchronize the current renderer before the first visible control paints,
// without keeping a reference to it across frames.
func scaleRenderer(u *f.UI) f.Element {
	return f.NewCustom(func(r *f.Renderer, _ f.Rect) {
		if scale := u.TextScale(); r.TextScale() != scale {
			_ = r.SetTextScale(scale) // already validated by UI.SetTextScale
			u.Post(u.SnapLayout)
		}
	}).Size(1, 1).NoShrink()
}

func (z *desktopZoom) dimensions(u *f.UI) (int, int) {
	// Fit the smallest supported layout without losing the user's preference
	// when a window is tiled. Restore it automatically as the window grows.
	limit := max(100, min(z.width*100/640, z.height*100/540))
	actual := min(z.percent, limit)
	if current := u.TextScale(); current != z.applied {
		z.base = current // keep the desktop accessibility preference
	}
	z.factor = float64(actual) / 100
	scale := max(0.5, min(4, z.base*z.factor))
	if u.TextScale() != scale {
		_ = u.SetTextScale(scale) // bounded to FluidUI's supported range
		u.SnapLayout()
	}
	z.applied = scale
	text := fmt.Sprintf("%d%%", z.percent)
	if actual < z.percent {
		text += fmt.Sprintf(" (fit %d%%)", actual)
	}
	z.label.Set(text)
	return z.width * 100 / actual, z.height * 100 / actual
}

func (z *desktopZoom) set(u *f.UI, percent int) {
	percent = min(maxZoom, max(minZoom, percent))
	if z.percent == percent {
		return
	}
	z.percent = percent
	z.relayout()
	u.Announce("UI scale " + z.label.Get())
	if z.path != "" {
		if os.MkdirAll(filepath.Dir(z.path), 0700) != nil || os.WriteFile(z.path, []byte(strconv.Itoa(percent)), 0600) != nil {
			u.Announce("UI scale changed for this window only. Check configuration permissions.")
		}
	}
}

func (z *desktopZoom) key(u *f.UI, k f.Key, mod f.Modifiers) bool {
	if !(mod.Control || mod.Meta) || mod.Alt || strings.HasPrefix(u.Focused(), "terminal-screen") || u.Visible("vault-confirm") {
		return false
	}
	switch k {
	case f.KeyEqual, f.KeyNumpadAdd, "+":
		z.set(u, z.percent+zoomStep)
	case f.KeyMinus, f.KeyNumpadSubtract:
		z.set(u, z.percent-zoomStep)
	case f.Key0, f.KeyNumpad0:
		z.set(u, 100)
	default:
		return false
	}
	return true
}

func (z *desktopZoom) controls(u *f.UI) f.Element {
	return f.FlexRow(
		chromeText("UI scale", ink).Weight(headingWeight), space(),
		f.Button("−").ID("zoom-out").Small().Variant(f.Outline).AccessibleName("Zoom out").WithTooltip("Zoom out · Ctrl/Cmd −").OnClick(func() { z.set(u, z.percent-zoomStep) }),
		chromeText("", steel).ID("zoom-value").BindText(z.label).MinWidth(f.Px(38)),
		f.Button("+").ID("zoom-in").Small().Variant(f.Outline).AccessibleName("Zoom in").WithTooltip("Zoom in · Ctrl/Cmd +").OnClick(func() { z.set(u, z.percent+zoomStep) }),
		f.Button("Reset").ID("zoom-reset").Small().Variant(f.Ghost).WithTooltip("Reset UI scale · Ctrl/Cmd 0").OnClick(func() { z.set(u, 100) }),
	).Align(f.AlignCenter).Gap(spaceSM)
}
