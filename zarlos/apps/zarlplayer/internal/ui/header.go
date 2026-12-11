package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

// boldLine keeps metadata from injecting terminal styles or additional rows.
func (m *model) boldLine(b uv.Screen, x, y, w int, s string, c theme.Color) {
	if x < 0 || x >= m.width || y < 0 || y >= m.height || w <= 0 {
		return
	}
	w = min(w, m.width-x)
	uv.NewStyledString(c.FG()+"\x1b[1m"+ansi.Truncate(tableText(s), w, "")+"\x1b[0m").Draw(b, uv.Rect(x, y, w, 1))
}

func (m *model) drawNowPlaying(b uv.Screen) {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	top := m.headerMediaRows()
	ax, ay, aw, ah := m.artRect()
	m.artText(b, ax, ay, aw, ah)
	x, end, compact := m.normalAudioLayout()
	audioX, audioY, audioW, audioRows := m.normalAudioRect()
	if audioW > 0 {
		m.drawAudioPanel(b, audioX, audioY, audioW, audioRows)
	}
	if compact {
		title := m.playback.Track.Title
		if title == "" {
			title = nothingPlayingMessage
		}
		if audioY > ay {
			m.boldLine(b, x, ay, m.width-x, title, m.palette.Fg)
		}
		if audioY > ay+1 {
			m.line(b, x, ay+1, m.width-x, m.playback.Track.Artist, m.palette.Fg)
		}
		return
	}
	if x >= end {
		return
	}
	w := end - x
	t := m.playback.Track
	title := t.Title
	if title == "" {
		title = nothingPlayingMessage
	}
	fields := []struct{ label, value string }{
		{"track:", title}, {"artist:", t.Artist}, {"album:", t.Album},
		{"label:", t.Label}, {"released:", t.Released},
	}
	for row, field := range fields {
		if row >= top {
			break
		}
		value := field.value
		if value == "" && row >= 3 {
			value = "—"
		}
		m.line(b, x, ay+row, w, field.label, m.palette.Muted)
		valueX := x + len(releasedLabel)
		if valueX < end {
			if row == 0 {
				m.boldLine(b, valueX, ay+row, end-valueX, value, m.palette.Fg)
			} else {
				valueColor := m.metadataValueColour(field.label)
				m.line(b, valueX, ay+row, end-valueX, tableText(value), valueColor)
			}
		}
	}
	if top > 6 {
		if top > 5 {
			m.chromeLine(b, x, ay+5, w, m.chrome().PaneTitle("now playing", w, false))
		}
		m.line(b, x, ay+6, w, m.playbackModes(), m.palette.Subtle)
	}
}

func (m *model) playbackModes() string {
	var modes []string
	if m.playback.Shuffle {
		modes = append(modes, "shuffle")
	}
	if m.playback.Repeat != "" && m.playback.Repeat != "off" {
		modes = append(modes, "repeat "+m.playback.Repeat)
	}
	return strings.Join(modes, " · ")
}

// drawFullscreenMetadata places value-only lines inside the image's lower-right corner.
func (m *model) drawFullscreenMetadata(b uv.Screen, y int) {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	x, artY, cols, rows := m.artRect()
	right := min(m.width, x+cols)
	blockW := min(cols, max(0, m.width/3))
	if blockW < 1 || rows < 2 {
		return
	}
	fields := []struct {
		value string
		color theme.Color
	}{
		{m.playback.Track.Label, m.metadataValueColour("label:")},
		{m.playback.Track.Released, m.metadataValueColour("released:")},
	}
	for i, field := range fields {
		row := y + i
		if row < artY || row >= artY+rows || row >= m.height-1 || field.value == "" {
			continue
		}
		text := ansi.Truncate(tableText(field.value), blockW, "")
		cells := ansi.StringWidth(text)
		if cells == 0 {
			continue
		}
		// Only the value and one preceding cell are opaque over native artwork.
		left := max(x, right-cells-1)
		if m.palette.Bg != "" {
			uv.NewStyledString(field.color.FG()+m.palette.Bg.BG()+strings.Repeat(" ", right-left)).Draw(b, uv.Rect(left, row, right-left, 1))
			uv.NewStyledString(field.color.FG()+m.palette.Bg.BG()+text).Draw(b, uv.Rect(right-cells, row, cells, 1))
		} else {
			m.line(b, right-cells, row, cells, text, field.color)
		}
	}
}

// drawArtCaption renders artist, album and song on the fullscreen caption row.
func (m *model) drawArtCaption(b uv.Screen) {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	t := m.playback.Track
	if t.URI != "" {
		parts := []struct {
			text  string
			color theme.Color
		}{
			{t.Artist, m.palette.Primary},
			{t.Album, m.palette.Secondary},
			{t.Title, m.palette.Fg},
		}
		var spans []struct {
			text  string
			color theme.Color
		}
		for _, part := range parts {
			text := tableText(part.text)
			if text == "" {
				continue
			}
			if len(spans) > 0 {
				spans = append(spans, struct {
					text  string
					color theme.Color
				}{" - ", m.palette.Fg})
			}
			spans = append(spans, struct {
				text  string
				color theme.Color
			}{text, part.color})
		}
		var caption strings.Builder
		for _, span := range spans {
			caption.WriteString(span.text)
		}
		remaining := ansi.StringWidth(ansi.Truncate(caption.String(), m.width, ""))
		x := (m.width - remaining) / 2
		for _, span := range spans {
			if remaining <= 0 {
				break
			}
			text := ansi.Truncate(span.text, remaining, "")
			cells := ansi.StringWidth(text)
			if cells > 0 {
				m.boldLine(b, x, 2, cells, text, span.color)
				x += cells
				remaining -= cells
			}
		}
	}
}

// drawProgress paints exactly one terminal row, including the time label.
func (m *model) drawProgress(b uv.Screen, y int) {
	w := m.width
	if w <= 0 || y < 0 || y >= m.height {
		return
	}
	p := m.playback
	// Reserve the entire normal row for progress; volume is displayed once in
	// the bottom status lane, alongside the connection indicator.
	offset := 0
	if w >= 7 {
		offset = 4
		icon := "■"
		if p.Playing {
			icon = "▶"
		} else if p.Track.URI != "" {
			icon = "⏸"
		}
		m.boldLine(b, 1, y, offset-1, icon, m.palette.Primary)
		w -= offset
	}
	elapsed := clock(p.PositionMS)
	duration := "—"
	filled := 0
	if p.Track.DurationMS > 0 {
		duration = clock(p.Track.DurationMS)
		fraction := float64(max(int64(0), p.PositionMS)) / float64(p.Track.DurationMS)
		if fraction > 1 {
			fraction = 1
		}
		filled = int(fraction * float64(w))
	}
	label := []rune(ansi.Truncate(elapsed+" / "+duration, w, ""))
	start := (w - len(label)) / 2
	for x := range w {
		fg, bg := m.palette.Selection, m.palette.Selection
		if x < filled {
			fg, bg = m.palette.Primary, m.palette.Primary
		}
		text := "█"
		style := ""
		if x >= start && x < start+len(label) {
			text = string(label[x-start])
			fg = m.palette.Fg
			if x < filled {
				fg = m.palette.Bg
			}
			style = "\x1b[1m"
		}
		uv.NewStyledString(fg.FG()+bg.BG()+style+text+"\x1b[0m").Draw(b, uv.Rect(x+offset, y, 1, 1))
	}
}

func (m *model) drawBottomBar(b uv.Screen) {
	w, y := m.width, m.height-1
	if w <= 0 || y < 0 {
		return
	}
	status, colour := m.footerStatus(time.Now())
	indicators := m.palette.Subtle.On(fmt.Sprintf("🔊 %d%%", max(0, min(100, m.playback.Volume)))) + " " + m.connectionIndicator()
	if w < 24 {
		indicators = m.connectionIndicator()
	}
	line := m.chrome().Status(colour.On(tableText(status)), indicators, w)
	m.chromeLine(b, 0, y, w, line)
}

func (m *model) connectionIndicator() string {
	return m.chrome().Connection(m.playback.Ready, m.options.Demo)
}

// spectrumColour interpolates the palette's warning, primary and success stops.
func spectrumColour(palette theme.Theme, row, h int) theme.Color {
	if h <= 1 {
		return palette.Primary
	}
	row = max(0, min(row, h-1))
	stops := [3]theme.Color{palette.Warning, palette.Primary, palette.Success}
	position := row * 2 * 256 / (h - 1)
	segment := min(1, position/256)
	blend := position - segment*256
	if blend == 0 {
		return stops[segment]
	}
	var rgb [3]int
	a, b := spectrumRGB(stops[segment]), spectrumRGB(stops[segment+1])
	for i := range rgb {
		rgb[i] = (a[i]*(256-blend) + b[i]*blend) / 256
	}
	return theme.Color(fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]))
}

// spectrumRGB accepts standard #rrggbb and #rgb theme colours.
func spectrumRGB(c theme.Color) [3]int {
	s := strings.TrimPrefix(string(c), "#")
	if len(s) == 3 {
		s = fmt.Sprintf("%c%c%c%c%c%c", s[0], s[0], s[1], s[1], s[2], s[2])
	}
	if len(s) != 6 {
		return [3]int{}
	}
	var rgb [3]int
	for i := range rgb {
		v, err := strconv.ParseUint(s[i*2:i*2+2], 16, 8)
		if err != nil {
			return [3]int{}
		}
		rgb[i] = int(v)
	}
	return rgb
}
