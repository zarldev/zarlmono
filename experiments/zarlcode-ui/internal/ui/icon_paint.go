package ui

import (
	"image/color"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/icons"
)

// Install after cues have been bound. The cache lives in the paint closures
// of this view, never across windows. The original widget still owns its
// layout, focus, accessibility, tooltip, activation and current icon.
func bindCachedIcons(u *f.UI) {
	var cache icons.Cache
	for _, info := range u.Inspect() {
		w, ok := u.Lookup(info.ID)
		if !ok || (w.Kind != f.ButtonKind && w.Kind != f.ToggleKind) {
			continue
		}
		switch {
		case w.PaintControl != nil && w.Icons.Leading.Valid():
			cacheIconAction(w, &cache)
		case w.Icon != "":
			cacheLabelIcon(u, w, &cache)
		}
	}
}

func cacheIconAction(button *f.Widget, cache *icons.Cache) {
	paint := button.PaintControl
	button.PaintControl = func(r *f.Renderer, w *f.Widget, state f.ControlState) bool {
		ink := r.Theme.Foreground
		if w.Kind == f.ToggleKind {
			if state.Progress != nil {
				ink = blendIcon(ink, r.Theme.Ring, state.Progress.Checked)
			} else if state.Checked {
				ink = r.Theme.Ring
			}
		} else if w.Variant == f.Secondary {
			ink = r.Theme.SecondaryForeground
		}
		// FluidUI's square icon buttons use an eight-point inset. Read the
		// glyph on every paint (copy/check, Bell, expand/restore).
		glyph := w.Icons.Leading
		box, bitmap := cache.Resolve(glyph, ink, w.Bounds.Inset(8), r.Scale())
		if bitmap == nil {
			return paint(r, w, state)
		}
		// PaintControl receives a display copy. Let the original painter draw
		// the button surface, including skin-specific focus and hover effects.
		w.Icons = f.IconSlots{}
		paint(r, w, state)
		r.WithOpacity(state.DisabledOpacity(.45), func() {
			drawGlyph(r, bitmap, box, glyph, ink)
		})
		return true
	}
}

func drawGlyph(r *f.Renderer, bitmap *f.Bitmap, b f.Rect, glyph lucide.Icon, ink color.NRGBA) {
	if err := r.DrawBitmap(b, bitmap, f.ImageContain, 0); err != nil {
		_ = r.DrawIcon(b, glyph, f.IconOptions{Color: ink})
	}
}

func blendIcon(a, b color.NRGBA, mix float64) color.NRGBA {
	t := max(0, min(1, mix))
	channel := func(x, y uint8) uint8 { return uint8(float64(x)*(1-t) + float64(y)*t + .5) }
	return color.NRGBA{R: channel(a.R, b.R), G: channel(a.G, b.G), B: channel(a.B, b.B), A: channel(a.A, b.A)}
}

// Labelled actions keep the toolkit's 16-point leading slot and 8-point gap.
// Suppress its glyph with transparent ink, not an empty slot: this preserves
// the original text measurement, ellipsis and alignment.
func cacheLabelIcon(u *f.UI, button *f.Widget, cache *icons.Cache) {
	previous := button.PaintControl
	button.PaintControl = func(r *f.Renderer, w *f.Widget, state f.ControlState) bool {
		if previous != nil && previous(r, w, state) {
			return true
		}
		glyph, ok := lucide.Lookup(w.Icon)
		if !ok || w.Variant != f.Ghost {
			return false
		}
		box, style := w.Bounds, f.TextProps{Size: w.Size, Weight: w.Weight}
		ink := r.Theme.Foreground
		skin := u.Skin()
		if previous != nil {
			// A cue painter that returns false uses the built-in button path.
			skin = nil
		}
		if skin != nil {
			pad := min(8., max(0, (box.W-16)/2))
			p := f.Edges{Left: pad, Right: pad}
			if w.Flex != nil && w.Flex.Padding != (f.Edges{}) {
				p = w.Flex.Padding
			}
			box = f.Rect{X: box.X + p.Left, Y: box.Y + p.Top, W: box.W - p.Left - p.Right, H: box.H - p.Top - p.Bottom}
			style = f.TextProps{Size: 13, Weight: 500}
		} else {
			if w.LabelStart {
				box.X += 12
				box.W -= 24
			}
			if state.Progress != nil {
				ink = blendIcon(ink, r.Theme.AccentForeground, state.Progress.Hover)
			} else if state.Hovered {
				ink = r.Theme.AccentForeground
			}
		}
		if style.Size == 0 {
			style.Size = 14
		}
		if style.Weight == 0 {
			style.Weight = 500
		}
		x := box.X
		if !w.LabelStart {
			width, _ := r.Measure(w.Text, style.Size, style.Weight)
			x += max(0, (box.W-width-24)/2)
		}
		bounds := f.Rect{X: x, Y: box.Y + (box.H-16)/2, W: 16, H: 16}
		dest, bitmap := cache.Resolve(glyph, ink, bounds, r.Scale())
		if bitmap == nil {
			return false
		}
		w.Icons.Options.Color = color.NRGBA{}
		opacity := state.DisabledOpacity(.45)
		if skin == nil || !skin.PaintControl(r, w, state) {
			opacity = state.DisabledOpacity(.5)
			r.Button(w.Bounds, "", w.Variant, state.State)
			r.WithOpacity(opacity, func() { r.DrawControlLabel(box, w, style, ink) })
		}
		r.WithOpacity(opacity, func() {
			r.Clip(box, 0, func() { drawGlyph(r, bitmap, dest, glyph, ink) })
		})
		return true
	}
}
