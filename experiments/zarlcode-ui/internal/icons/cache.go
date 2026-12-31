// Package icons caches rasterised desktop glyphs for one FluidUI window.
package icons

import (
	"image/color"
	"math"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// Bound both dimensions of the cache: a continuously changing theme or a
// sequence of fractional display scales must not retain every past bitmap.
const (
	capacity  = 64
	maxPixels = 128
)

type key struct {
	glyph lucide.Icon
	ink   color.NRGBA
	box   f.Rect // glyph bounds relative to the tile, in physical pixels
}

type tile struct {
	key
	bitmap *f.Bitmap
}

// Cache is used only by its window's render thread. The zero value is ready
// for use. FluidUI bitmaps own no native handles.
type Cache struct {
	entries [capacity]tile
	next    int
}

// Resolve centres a Lucide glyph at the requested size. The destination
// rectangle is pixel-aligned, but the glyph inside retains subpixel offsets
// so a half-pixel centre doesn't move when the adjacent text changes width.
// A nil bitmap asks the caller to retain the toolkit painter.
func (c *Cache) Resolve(glyph lucide.Icon, ink color.NRGBA, bounds f.Rect, scale float64) (f.Rect, *f.Bitmap) {
	size := min(bounds.W, bounds.H)
	if !glyph.Valid() || ink.A == 0 || size*scale < 1 || size*scale > maxPixels {
		return bounds, nil
	}
	// Quantise placement to avoid one entry per animation frame. Whole-pixel
	// translations reuse the same tile, regardless of widget or window size.
	quarter := func(n float64) float64 { return math.Round(n*scale*4) / 4 }
	x := quarter(bounds.X + (bounds.W-size)/2)
	y := quarter(bounds.Y + (bounds.H-size)/2)
	box := f.Rect{X: x - math.Floor(x), Y: y - math.Floor(y), W: quarter(size), H: quarter(size)}
	pixels := math.Ceil(max(box.X, box.Y) + box.W)
	if !(pixels >= 1 && pixels <= maxPixels) {
		return bounds, nil
	}
	dest := f.Rect{X: math.Floor(x) / scale, Y: math.Floor(y) / scale, W: pixels / scale, H: pixels / scale}
	return dest, c.raster(key{glyph, ink, box}, int(pixels))
}

func (c *Cache) raster(k key, pixels int) *f.Bitmap {
	for i := range c.entries {
		if c.entries[i].key == k {
			return c.entries[i].bitmap
		}
	}
	// Use FluidUI's reference painter with the original paths, round joins
	// and stroke proportions. Native vector draws otherwise grow the GPU
	// triangle queue to the high-water mark of all icons in the first frame.
	cpu, err := f.NewRenderer(pixels, pixels, 1, f.Theme{})
	if err != nil {
		return nil
	}
	defer cpu.Close()
	if err := cpu.DrawIcon(k.box, k.glyph, f.IconOptions{Color: k.ink}); err != nil {
		return nil
	}
	bitmap, err := f.NewBitmap(cpu.Image())
	if err != nil {
		return nil
	}
	c.entries[c.next] = tile{k, bitmap}
	c.next = (c.next + 1) % len(c.entries)
	return bitmap
}
