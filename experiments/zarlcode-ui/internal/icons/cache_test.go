package icons_test

import (
	"image/color"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/icons"
)

func TestRasterMatchesLucide(t *testing.T) {
	var cache icons.Cache
	for _, tc := range []struct {
		name  string
		icon  lucide.Icon
		ink   color.NRGBA
		box   f.Rect
		scale float64
	}{
		{"dark", lucide.PanelLeft, f.NeutralDark().Foreground, f.Rect{X: 3, Y: 2, W: 16, H: 16}, 1},
		{"light", lucide.Settings, f.NeutralLight().Foreground, f.Rect{X: 2.5, Y: 1.25, W: 16, H: 16}, 1},
		{"fractional density", lucide.Pencil, f.NeutralLight().Foreground, f.Rect{X: 3, Y: 2, W: 18, H: 16}, 1.25},
		{"high density", lucide.Search, f.NeutralDark().Ring, f.Rect{X: 1.5, Y: 2, W: 20, H: 20}, 2},
		{"translucent", lucide.Bell, color.NRGBA{R: 180, G: 64, B: 32, A: 120}, f.Rect{X: 2, Y: 2, W: 12, H: 12}, 1.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref, err := f.NewRenderer(64, 64, tc.scale, f.NeutralDark())
			if err != nil {
				t.Fatal(err)
			}
			defer ref.Close()
			if err := ref.DrawIcon(tc.box, tc.icon, f.IconOptions{Color: tc.ink}); err != nil {
				t.Fatal(err)
			}
			actual, err := f.NewRenderer(64, 64, tc.scale, f.NeutralDark())
			if err != nil {
				t.Fatal(err)
			}
			defer actual.Close()
			box, bitmap := cache.Resolve(tc.icon, tc.ink, tc.box, tc.scale)
			if bitmap == nil {
				t.Fatal("no bitmap")
			}
			if err := actual.DrawBitmap(box, bitmap, f.ImageContain, 0); err != nil {
				t.Fatal(err)
			}
			want, got := ref.Image(), actual.Image()
			for i, v := range want.Pix {
				// Cairo alpha premultiplication can round one channel by a unit.
				if diff := int(got.Pix[i]) - int(v); diff < -1 || diff > 1 {
					t.Fatalf("byte %d: got %d, reference %d", i, got.Pix[i], v)
				}
			}
		})
	}
}

func TestWindowCache(t *testing.T) {
	var cache, other icons.Cache
	ink := f.NeutralDark().Foreground
	box := f.Rect{W: 16, H: 16}
	_, first := cache.Resolve(lucide.Copy, ink, box, 1)
	if first == nil {
		t.Fatal("first icon missing")
	}
	box.X += 32
	if _, hit := cache.Resolve(lucide.Copy, ink, box, 1); hit != first {
		t.Fatal("translation created a duplicate bitmap")
	}
	_, separate := other.Resolve(lucide.Copy, ink, box, 1)
	_, changed := cache.Resolve(lucide.Check, ink, box, 1)
	_, themed := cache.Resolve(lucide.Copy, f.NeutralLight().Foreground, box, 1)
	_, scaled := cache.Resolve(lucide.Copy, ink, box, 2)
	if separate == first || changed == first || themed == first || scaled == first {
		t.Fatal("the cache must distinguish window, glyph, palette and density")
	}
	if separate == nil || changed == nil || themed == nil || scaled == nil {
		t.Fatal("a supported glyph unexpectedly fell back to native drawing")
	}
	for i := range 64 {
		cache.Resolve(lucide.Plus, color.NRGBA{R: uint8(i), A: 255}, box, 1)
	}
	if _, tile := cache.Resolve(lucide.Copy, ink, box, 1); tile == first {
		t.Fatal("oldest entry not evicted")
	}
	for _, scale := range []float64{0, 10} {
		if _, tile := cache.Resolve(lucide.Copy, ink, box, scale); tile != nil {
			t.Errorf("expected native fallback for scale %v", scale)
		}
	}
}

func BenchmarkCachedGlyph(b *testing.B) {
	var cache icons.Cache
	ink := f.NeutralDark().Foreground
	box := f.Rect{W: 16, H: 16}
	_, first := cache.Resolve(lucide.Search, ink, box, 1)
	b.ReportAllocs()
	for b.Loop() {
		if _, hit := cache.Resolve(lucide.Search, ink, box, 1); hit != first {
			b.Fatal("cache miss")
		}
	}
}
