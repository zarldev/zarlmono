package ui

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// tableText removes terminal escapes and line/control characters before drawing a cell.
func tableText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, ansi.Strip(s))
}

type tableColumn struct {
	name  string
	width int
	value func(music.Track, int) string
}

// drawTrackTable draws a heading at y and playlist-ordered rows below it. The
// final two screen rows belong to the status and footer, not the table.
func (m *model) drawTrackTable(b uv.Screen, tracks []music.Track, y int) {
	w := m.width
	if w <= 0 || y < 0 || y >= m.listBottom() {
		return
	}
	now := time.Now() // One clock sample for every visible row in this draw.

	columns := []tableColumn{
		{"#", 8, func(_ music.Track, i int) string { return strconv.Itoa(i + 1) }},
		{"title", 0, func(t music.Track, _ int) string { return t.Title }},
		{"artist", 12, func(t music.Track, _ int) string { return t.Artist }},
		{"album", 12, func(t music.Track, _ int) string { return t.Album }},
		{"added", 10, func(t music.Track, _ int) string {
			return relativeAdded(t.AddedAt, now)
		}},
		{"duration", 8, func(t music.Track, _ int) string {
			if t.DurationMS <= 0 {
				return "—"
			}
			return clock(t.DurationMS)
		}},
	}
	albumView := m.page == pageTracks && strings.HasPrefix(m.playlistID, "spotify:album:")
	if albumView {
		// An album caption already supplies its context. Prioritise song titles
		// over padding and repeated credits, without dropping useful columns.
		columns[0].width = max(2, len(strconv.Itoa(len(tracks))))
		columns[2].width = min(30, max(18, w/5))
		columns[3].width = min(24, max(14, w/6))
	}
	// The added column is useful only when at least one row has a date. When
	// present, reserve it only if the other metadata can remain readable.
	hasDates := false
	for _, track := range tracks {
		if !track.AddedAt.IsZero() {
			hasDates = true
			break
		}
	}

	// Retain room for row numbers. Shorten duration only
	// where its heading cannot fit alongside readable dated metadata.
	if hasDates && w >= 89 && w < 100 {
		columns[5].width = 5
	}
	// Marker and number/duration are retained while practical; metadata is
	// removed from right to left to leave titles readable on smaller screens.
	active := []int{0, 1, 2, 3, 5}
	if hasDates && w >= 89 {
		active = []int{0, 1, 2, 3, 4, 5}
	}
	titleWidth := func() int {
		fixed := 2 + len(active) - 1 // marker and one space between cells
		for _, index := range active {
			if index != 1 {
				fixed += columns[index].width
			}
		}
		return w - fixed
	}
	for _, drop := range []int{4, 3, 2} {
		if titleWidth() >= 15 {
			break
		}
		for j, index := range active {
			if index == drop {
				active = append(active[:j], active[j+1:]...)
				break
			}
		}
	}
	if titleWidth() < 15 {
		active = []int{0, 1} // drop duration before shortening the title further
	}
	if titleWidth() < 1 {
		active = []int{1}
	}
	switch {
	case albumView:
		columns[1].width = titleWidth()
	case w >= 80 && len(active) >= 5:
		// Give both descriptive columns 22 cells first, then grow them to
		// 24 before expanding the title beyond its 15-cell minimum. Wider
		// screens grow the title to 30 before giving metadata the rest.
		columns[2].width, columns[3].width = 22, 22
		extra := titleWidth() - 15
		if extra < 0 {
			columns[2].width += extra // retain the full headings and 15-cell title at 80
			extra = 0
		}
		columns[1].width = 15
		for extra > 0 && (columns[2].width < 24 || columns[3].width < 24) {
			if columns[2].width <= columns[3].width {
				columns[2].width++
			} else {
				columns[3].width++
			}
			extra--
		}
		grow := min(extra, 30-columns[1].width)
		columns[1].width += grow
		extra -= grow
		columns[2].width += extra / 2
		columns[3].width += extra - extra/2
	default:
		columns[1].width = titleWidth()
	}
	if columns[1].width < 0 {
		columns[1].width = 0
	}

	draw := func(row int, t music.Track, index int, header bool) {
		playing := !header && t.URI != "" && t.URI == m.playback.Track.URI
		selected := !header && index == m.selected
		color, bold := m.rowStyle(selected, playing)
		marker := m.rowMarker(selected, playing)
		if header {
			color, bold = m.palette.Subtle, true
		}
		if !header {
			m.line(b, 0, row, min(2, w), marker, color)
		}
		x := 2
		for _, ci := range active {
			col := columns[ci]
			if x >= w {
				break
			}
			value := col.name
			if !header {
				value = col.value(t, index)
			}
			if ci == 5 && !header && col.width > 0 {
				value = strings.Repeat(" ", max(0, col.width-ansi.StringWidth(value))) + value
			}
			cellColor := color
			if !header && !selected && !playing && ci >= 2 {
				cellColor = m.palette.Subtle
				if ci == 5 {
					cellColor = m.palette.Secondary
				}
			}
			if bold {
				m.boldLine(b, x, row, col.width, value, cellColor)
			} else {
				m.line(b, x, row, col.width, tableText(value), cellColor)
			}
			x += col.width + 1
		}
		if selected {
			var cells strings.Builder
			cells.WriteString(marker)
			for _, ci := range active {
				col := columns[ci]
				value := col.value(t, index)
				if ci == 5 {
					value = strings.Repeat(" ", max(0, col.width-ansi.StringWidth(value))) + value
				}
				cells.WriteString(ansi.Truncate(tableText(value), col.width, ""))
				cells.WriteString(strings.Repeat(" ", max(0, col.width-ansi.StringWidth(ansi.Truncate(tableText(value), col.width, "")))+1))
			}
			m.selectionLine(b, 0, row, w, cells.String())
		}
	}
	draw(y, music.Track{}, -1, true)
	available := max(0, m.listBottom()-y-1)
	start := m.browserStart(0, len(tracks), m.selected, available)
	for i := start; i < len(tracks) && i-start < available; i++ {
		draw(y+1+i-start, tracks[i], i, false)
	}
}
