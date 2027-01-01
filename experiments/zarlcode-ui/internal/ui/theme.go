package ui

import (
	"image/color"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Keep the existing color tokens shared by custom widgets and FluidUI. The
// composition root may replace them once before any view construction.
var (
	defaultPalette = carbonPalette()
	headerSlashes  = defaultPalette.headerSlashes
	carbon         = defaultPalette.background
	raised         = defaultPalette.surface
	graphite       = defaultPalette.subtle
	selection      = defaultPalette.selection
	ink            = defaultPalette.text
	muted          = defaultPalette.muted
	steel          = defaultPalette.primary
	mauve          = defaultPalette.accent
	sage           = defaultPalette.success
	amber          = defaultPalette.warning
	salmon         = defaultPalette.danger
	guide          = defaultPalette.border
	focus          = defaultPalette.focus
)

const (
	metaSize      = 12
	controlSize   = 13
	titleSize     = 14
	headingWeight = 650

	spaceXS          = 4
	spaceSM          = 8
	spaceMD          = 12
	spaceLG          = 16
	rowHeightCompact = 26
	rowHeightDetail  = 22
)

type statusVisual struct {
	Glyph string
	Color color.NRGBA
}

func visualStatus(state ActivityState) statusVisual {
	switch state {
	case ActivityStates.RUNNING:
		return statusVisual{Glyph: "◌", Color: amber}
	case ActivityStates.DONE:
		return statusVisual{Glyph: "✓", Color: sage}
	case ActivityStates.FAILED:
		return statusVisual{Glyph: "×", Color: salmon}
	case ActivityStates.BACKGROUND:
		return statusVisual{Glyph: "↗", Color: steel}
	default:
		return statusVisual{Glyph: "•", Color: muted}
	}
}

// Both live and replay windows use this shared palette, not a per-window setting.
func carbonCopy() f.Theme {
	t := f.NeutralDark()
	if sealStartupTheme() {
		t = f.NeutralLight()
	}
	t.Background, t.Foreground = carbon, ink
	t.Card, t.CardForeground = raised, ink
	t.Popover, t.PopoverForeground = raised, ink
	t.Primary, t.PrimaryForeground = steel, carbon
	t.Secondary, t.SecondaryForeground = graphite, ink
	t.Muted, t.MutedForeground = graphite, muted
	t.Accent, t.AccentForeground = selection, ink
	t.Destructive, t.DestructiveForeground = salmon, carbon
	t.Border, t.Input, t.Ring = guide, guide, focus
	t.Radius = 4
	return t
}

// Chrome follows the UI font. Code, transcripts and timers use the mono face.
func chromeText(text string, shade color.NRGBA) f.Element {
	return f.Text(text).FontSize(controlSize).Color(shade).Truncate()
}

func chromeHeading(text string) f.Element {
	return chromeText(text, ink).FontSize(titleSize).Weight(headingWeight).MinWidth(f.Px(0))
}

// Session and process lists use the same two-line hierarchy. Fit the status
// before the secondary context so narrow panes never hide it behind a title.
func paintStatusRow(r *f.Renderer, b f.Rect, row f.VirtualRowState, selected bool, title, status, context string, shade color.NRGBA) {
	b.H -= spaceXS
	if selected {
		r.Fill(b, spaceXS, selection)
	} else if row.Hovered {
		r.Fill(b, spaceXS, graphite)
	}
	if row.Focused || selected {
		stripe := steel
		if row.Focused {
			stripe = focus
		}
		r.Fill(f.Rect{X: b.X, Y: b.Y + spaceXS, W: 2, H: b.H - spaceSM}, 0, stripe)
	}
	b.X += spaceMD
	b.W -= spaceMD + spaceSM
	b.H /= 2
	heading, _ := fitToolText(title, b.W, rendererTextWidth(r, titleSize, headingWeight))
	r.Text(b, heading, titleSize, headingWeight, ink, false)
	b.Y += b.H
	measure := rendererTextWidth(r, metaSize, 400)
	caption, _ := fitToolText(status, b.W, measure)
	r.Text(b, caption, metaSize, 400, shade, false)
	if context == "" || caption != status {
		return
	}
	offset := measure(caption) + spaceSM
	b.X += offset
	b.W -= offset
	if b.W >= 3*metaSize {
		detail, _ := fitToolText(context, b.W, measure)
		r.Text(b, detail, metaSize, 400, muted, false)
	}
}

func label(text string, c color.NRGBA) f.Element {
	return chromeText(text, c).WithFontFamily(f.MonospaceFont)
}

func rule() f.Element  { return f.FlexRow().Height(f.Px(1)).NoShrink().Background(f.Solid(graphite)) }
func space() f.Element { return f.FlexRow().Grow(1) }
