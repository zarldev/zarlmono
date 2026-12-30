package ui

import (
	"math"
	"sort"

	"github.com/rivo/uniseg"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

const (
	toolTextSize   = 13
	toolMetaSize   = 12
	toolTextWeight = 400
	toolHeadWeight = 650
	toolMetaWeight = 500

	conversationTextInset = 16
	detailTextInset       = 7
	toolInspectWidth      = 68
)

func (l line) isTool() bool {
	return l.legacyTool || l.call != 0 || l.fold != 0 || l.controlID != 0 || l.diffMessage != 0
}

func (l line) hasInspectAction() bool { return l.call != 0 && l.section == "" }

func (l line) textStyle(detail bool) (size float64, weight int) {
	if l.heading || l.groupHeader {
		return toolTextSize, toolHeadWeight
	}
	if detail || l.isTool() {
		return toolTextSize, toolTextWeight
	}
	return 15, 400
}

func toolInspectReserve(width, scale float64) float64 {
	return min(width/3, toolInspectWidth*scale)
}

// Fit a single line in renderer units, not terminal cells. Keep the byte
// length of the visible source so pointer selection never selects the ellipsis.
func fitToolText(text string, width float64, measure func(string) float64) (string, int) {
	if width <= 0 {
		return "", 0
	}
	if measure(text) <= width {
		return text, len(text)
	}
	const ellipsis = "…"
	if measure(ellipsis) > width {
		return "", 0
	}
	ends := graphemeEnds(text)
	n := sort.Search(len(ends), func(i int) bool { return measure(text[:ends[i]]+ellipsis) > width })
	if n == 0 {
		return ellipsis, 0
	}
	end := ends[n-1]
	return text[:end] + ellipsis, end
}

func graphemeEnds(text string) []int {
	var ends []int
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		_, end := g.Positions()
		ends = append(ends, end)
	}
	return ends
}

// Choose the nearest measured grapheme boundary in a visible piece of text.
func toolTextOffset(text string, x float64, measure func(string) float64) int {
	if x <= 0 || text == "" {
		return 0
	}
	if x >= measure(text) {
		return len(text)
	}
	ends := graphemeEnds(text)
	i := sort.Search(len(ends), func(i int) bool { return measure(text[:ends[i]]) >= x })
	left := 0
	if i > 0 {
		left = ends[i-1]
	}
	right := ends[i]
	if x < (measure(text[:left])+measure(text[:right]))/2 {
		return left
	}
	return right
}

func rendererTextWidth(r *f.Renderer, size float64, weight int) func(string) float64 {
	return func(text string) float64 {
		width, _ := r.Measure(text, size, weight)
		return width
	}
}

func uiMonoTextWidth(u *f.UI, size float64, weight int) func(string) float64 {
	return func(text string) float64 {
		if u.MeasureWidget != nil {
			width, _ := u.MeasureWidget(&f.Widget{Kind: f.TextKind, Text: text, FontFamily: f.MonospaceFont, Size: size, Weight: weight})
			return width
		}
		return float64(uniseg.StringWidth(text)) * size * 0.6 * u.TextScale()
	}
}

// Tool detail projection wraps literal output by cells. Measure a run of
// monospace glyphs in logical pixels at the current scale; keep a little room
// for fallback glyphs and the inspector's scrollbar.
func (c *chats) toolDetailColumns() int {
	u := c.inspector.ui
	const sample = "MMMMMMMM"
	cell := uiMonoTextWidth(u, toolTextSize, toolHeadWeight)(sample) / float64(len(sample))
	const insets = 2*10 + 10 + 2*detailTextInset
	width := float64(c.inspectorWidth() - insets)
	if c.inspector.showTree.Get() {
		width -= c.fileRailWidth() + spaceSM
	}
	return max(2, int(math.Floor(width/max(cell, 8*u.TextScale()))))
}

// Give files about a third of the inspector. Cap the list at both ends so
// narrow inspectors keep a readable patch and expanded ones favour code.
func (c *chats) fileRailWidth() float64 {
	available := float64(c.inspectorWidth() - 3*spaceSM)
	return min(260*c.zoom.factor, max(110, available/3))
}

// The same measured width and clipping are used for file, catalog and
// completion rows, including fallback glyphs and non-default text scales.
func paintToolLabel(r *f.Renderer, b f.Rect, text string) {
	if b.W <= 0 {
		return
	}
	fitted, _ := fitToolText(text, b.W, rendererTextWidth(r, toolTextSize, toolTextWeight))
	r.Clip(b, 0, func() { r.Text(b, fitted, toolTextSize, toolTextWeight, ink, false) })
}
