package ui

import (
	"strings"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

// rowStyle gives playback precedence over focus, without making an unfocused row dim.
func (m *model) rowStyle(selected, playing bool) (theme.Color, bool) {
	switch {
	case playing:
		if selected {
			return m.palette.Fg, true
		}
		return m.palette.Success, true
	case selected:
		return m.palette.Fg, true
	default:
		return m.palette.Fg, false
	}
}

// rowMarker reserves the same two cells in both track views.
func (m *model) rowMarker(selected, playing bool) string {
	activity := ""
	if playing {
		activity = "▶"
	}
	return m.chrome().MarkerFor(selected, activity)
}

func (m *model) sectionHeading(b uv.Screen, x, y, w int, title string, focused bool) {
	m.chromeLine(b, x, y, w, m.chrome().PaneTitle(title, w, focused))
}

func (m *model) metadataValueColour(label string) theme.Color {
	switch label {
	case "released:", releasedLabel:
		return m.palette.Secondary
	case "label:", labelLabel, addedLabel, savedLabel:
		return m.palette.Subtle
	default:
		return m.palette.Fg
	}
}

func (m *model) metadataStateColour(state string) theme.Color {
	state = strings.ToLower(strings.TrimSpace(state))
	if strings.HasPrefix(state, "cached · refresh unavailable") || httpFailureCode(state) == "429" || httpFailureCode(state) == "403" {
		return m.palette.Warning
	}
	if strings.HasPrefix(state, "error:") {
		return m.palette.Error
	}
	return m.palette.Muted
}
