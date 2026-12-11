package ui

import (
	"os"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/chrome"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func (m *model) chrome() chrome.Style {
	return chrome.Style{Theme: m.palette, ASCII: m.options.ASCII, Plain: os.Getenv("NO_COLOR") != ""}
}

// chromeLine accepts only application-authored chrome, not metadata or user input.
func (m *model) chromeLine(b uv.Screen, x, y, w int, text string) {
	if x < 0 || y < 0 || x >= m.width || y >= m.height || w <= 0 {
		return
	}
	w = min(w, m.width-x)
	uv.NewStyledString(ansi.Truncate(text, w, "")).Draw(b, uv.Rect(x, y, w, 1))
}

func resolvePlayerTheme(name string) (theme.Theme, bool) {
	if name == "" {
		return playerTheme(), true
	}
	return theme.ByName(name)
}
