package ui

import (
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

const overlayArt = "art"

// playerTheme resolves the shared catalogue default, without a personal theme file.
func playerTheme() theme.Theme {
	if shared, ok := theme.ByName("ansi-bbs"); ok {
		return shared
	}
	return theme.DarkDefault() // The catalogue may be built before the optional palette lands.
}

func (m *model) artRect() (int, int, int, int) {
	pxW, pxH := m.image.width, m.image.height
	if pxW < 1 || pxH < 1 {
		pxW, pxH = 192, 192
	}
	if m.overlay == overlayArt {
		maxW := max(0, m.width-4)
		maxW = (maxW*88 + 50) / 100
		maxW = (maxW*88 + 50) / 100
		// Keep the image size while leaving a blank row below the caption;
		// the remaining space beneath the artwork belongs to the spectrum.
		maxH := max(0, m.height-12)
		cols, rows := artSize(maxW, maxH, pxW, pxH)
		return (m.width - cols) / 2, 4, cols, rows
	}
	if !m.hasPlayingTrack() {
		return 0, 0, 0, 0
	}
	cols, rows := artSize(m.width/3, m.headerMediaRows(), pxW, pxH)
	return 0, 0, cols, rows
}

func (m *model) imagePlacement() string {
	if m.logs.active || m.splash || m.output == nil || len(m.image.png) == 0 || m.overlay != overlayArt && !m.hasPlayingTrack() {
		return ""
	}
	x, y, cols, rows := m.artRect()
	if m.overlay == overlayArt {
		return kittyPlacementAtZ(x, y, cols, rows, m.image.png, -1)
	}
	if m.overlay != "" && (!m.interactionVisible() || y+rows > m.interactionTop()-1) {
		return "" // Only hide header art when the interaction actually overlaps it.
	}
	return kittyPlacement(x, y, cols, rows, m.image.png)
}

const applicationLogo = `_____________________________________________/\\\\\\_____________________________________________________
 ____________________________________________\////\\\_____________________________________________________
  _______________________________________________\/\\\_________________________________________/\\\\\\\\\__
   __/\\\\\\\\\\\__/\\\\\\\\\_____/\\/\\\\\\\_____\/\\\_____/\\\\\\\\\_______/\\\\\__/\\\\\____/\\\/////\\\_
    _\///////\\\/__\////////\\\___\/\\\/////\\\____\/\\\____\////////\\\____/\\\///\\\\\///\\\_\/\\\\\\\\\\__
     ______/\\\/______/\\\\\\\\\\__\/\\\___\///_____\/\\\______/\\\\\\\\\\__\/\\\_\//\\\__\/\\\_\/\\\//////___
      ____/\\\/_______/\\\/////\\\__\/\\\____________\/\\\_____/\\\/////\\\__\/\\\__\/\\\__\/\\\_\/\\\_________
       __/\\\\\\\\\\\_\//\\\\\\\\/\\_\/\\\__________/\\\\\\\\\_\//\\\\\\\\/\\_\/\\\__\/\\\__\/\\\_\/\\\_________
        _\///////////___\////////\//__\///__________\/////////___\////////\//__\///___\///___\///__\///__________`

// ResponsiveASCIILogo returns the original wordmark rows only when all fit.
// The returned rows are independent of the caller's screen.
func ResponsiveASCIILogo(width, maxRows int) []string {
	lines := strings.Split(applicationLogo, "\n")
	if len(lines) > maxRows {
		return nil
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > width {
			return nil
		}
	}
	return lines
}

func responsiveASCIILogo(width, maxRows int) []string { return ResponsiveASCIILogo(width, maxRows) }

// DrawSplash paints the centered original wordmark or a bounded lowercase identity.
// It uses only the supplied screen dimensions and palette, without model state.
func DrawSplash(b uv.Screen, width, height int, palette theme.Theme) {
	lines := ResponsiveASCIILogo(width, max(0, height-2))
	if len(lines) == 0 {
		if width < len("zarlamp") || height < 1 {
			return
		}
		lines = []string{"zarlamp"}
		for _, line := range lines {
			uv.NewStyledString(palette.Primary.On(line)).Draw(b, uv.Rect((width-len(line))/2, height/2, len(line), 1))
		}
		return
	}
	logoWidth := 0
	for _, line := range lines {
		logoWidth = max(logoWidth, ansi.StringWidth(line))
	}
	for i, line := range lines {
		uv.NewStyledString(palette.Primary.On(line)).Draw(b, uv.Rect((width-logoWidth)/2, (height-len(lines))/2+i, logoWidth, 1))
	}
}

func (m *model) drawSplash(b uv.Screen) { DrawSplash(b, m.width, m.height, m.palette) }
