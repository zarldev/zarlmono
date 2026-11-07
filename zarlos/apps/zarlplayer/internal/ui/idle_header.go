package ui

import (
	uv "github.com/charmbracelet/ultraviolet"
)

// A loaded or paused track keeps its now-playing header; an empty slot uses ASCII.
func (m *model) hasPlayingTrack() bool {
	return m.playback.Track.URI != "" || m.playback.Track.Title != ""
}

func (m *model) idleLogo() []string {
	return m.chrome().Logo(applicationLogo, m.width, max(0, min(12, m.height-8)))
}

// headerRows is independent of playback state so starting, pausing or clearing
// a track cannot move the browser. Its last row is a divider when idle and the
// progress bar when a track is loaded.
func (m *model) headerRows() int {
	// Measure the original art without constructing its themed render strings.
	if logo := responsiveASCIILogo(m.width, max(0, min(12, m.height-8))-3); len(logo) > 0 {
		return len(logo) + 3 // the family logo's surrounding blank rows and divider
	}
	return min(6, max(1, m.height-3))
}

func (m *model) headerMediaRows() int { return max(0, m.headerRows()-1) }
func (m *model) progressY() int       { return m.headerRows() - 1 }

func (m *model) browserContentY() int {
	if m.page == libraryPageName {
		return m.headerRows()
	}
	return m.headerRows() + 2
}

func (m *model) drawIdleHeader(b uv.Screen) {
	w := m.width
	if w <= 0 || m.height <= 0 {
		return
	}
	rows := m.idleLogo()
	if len(rows) == 0 {
		if m.width >= 7 {
			m.centeredLine(b, m.headerMediaRows()/2, "zarlamp", m.palette.Primary)
		}
		m.chromeLine(b, 0, m.progressY(), w, m.chrome().Rule("", w, false))
	} else {
		for i, row := range rows {
			m.chromeLine(b, 0, i, w, row)
		}
	}
}
