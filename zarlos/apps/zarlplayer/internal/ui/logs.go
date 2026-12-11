package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const logsPollInterval = 500 * time.Millisecond

type logViewState struct {
	active     bool
	entries    []music.LogEntry
	dropped    uint64
	offset     int // first visible entry while paused
	follow     bool
	pending    bool
	nextPoll   time.Time
	generation uint64
	err        string
}

type logsResult struct {
	generation uint64
	details    music.LogDetails
	err        error
}

func (m *model) pollLogs(now time.Time) tea.Cmd {
	if !m.logs.active || m.logs.pending || now.Before(m.logs.nextPoll) {
		return nil
	}
	m.logs.pending = true
	m.logs.nextPoll = now.Add(logsPollInterval)
	gen := m.logs.generation
	return func() tea.Msg {
		r, err := m.service.Get(m.ctx, music.LOGS, "runtime", music.Query{Parts: music.Metadata, Policy: music.LocalOnly})
		if err != nil {
			return logsResult{generation: gen, err: err}
		}
		d, ok := r.Value.(music.LogDetails)
		if !ok {
			return logsResult{generation: gen, err: music.ErrUnsupported}
		}
		return logsResult{generation: gen, details: d}
	}
}

func (m *model) toggleLogs() tea.Cmd {
	m.logs.generation++
	m.logs.active = !m.logs.active
	if !m.logs.active {
		m.logs.pending = false
		return nil
	}
	m.logs.entries = nil
	m.logs.dropped = 0
	m.logs.offset = 0
	m.logs.follow = true
	m.logs.pending = false
	m.logs.err = ""
	m.logs.nextPoll = time.Time{}
	// Canceled in-flight work cannot deliver its result. Retry only loading
	// intents on return; preserve artwork already loaded and placed.
	if m.headerArt != nil {
		m.headerArt.cancelActive()
		if len(m.image.png) == 0 {
			m.headerGen++
			m.headerQueuedURL = ""
		}
	}
	if m.preview.loader != nil {
		m.preview.loader.cancelActive()
		if m.preview.url != "" && len(m.preview.art.png) == 0 {
			m.preview.generation++
			m.preview.attempted = false
		}
	}
	if m.lyrics.loader != nil {
		m.lyrics.loader.cancelActive()
		if m.lyrics.status == loadingLyrics || m.lyrics.status == lyricsLoadingFallback {
			m.lyrics.gen++
			m.lyrics.status = ""
		}
	}
	return m.pollLogs(time.Now())
}

func (m *model) receiveLogs(v logsResult) {
	if !m.logs.active || v.generation != m.logs.generation {
		return
	}
	m.logs.pending = false
	if v.err != nil {
		m.logs.err = "logs unavailable"
		return
	}
	m.logs.err = ""
	if !m.logs.follow && m.logs.offset < len(m.logs.entries) {
		anchor := m.logs.entries[m.logs.offset].Sequence
		m.logs.offset = 0
		for i, e := range v.details.Entries {
			if e.Sequence >= anchor {
				m.logs.offset = i
				break
			}
			m.logs.offset = i + 1
		}
	}
	m.logs.entries = append([]music.LogEntry(nil), v.details.Entries...)
	m.logs.dropped = v.details.Dropped
	m.clampLogs()
}

func (m *model) logsRows() int      { return max(0, m.height-4) }
func (m *model) logsMaxOffset() int { return max(0, len(m.logs.entries)-m.logsRows()) }
func (m *model) clampLogs() {
	if m.logs.follow {
		m.logs.offset = m.logsMaxOffset()
	} else {
		m.logs.offset = max(0, min(m.logs.offset, m.logsMaxOffset()))
	}
}
func (m *model) logsKey(key string) {
	step := max(1, m.logsRows()-1)
	switch key {
	case "up", "k":
		m.logs.offset--
		m.logs.follow = false
	case artistPickerDown, "j":
		m.logs.offset++
		m.logs.follow = false
	case pageUpKey:
		m.logs.offset -= step
		m.logs.follow = false
	case pageDownKey:
		m.logs.offset += step
		m.logs.follow = false
	case "home":
		m.logs.offset = 0
		m.logs.follow = false
	case "end":
		m.logs.follow = true
	}
	m.clampLogs()
}

func logRow(e music.LogEntry) string {
	fields := []string{e.Time.Local().Format("15:04:05"), e.Level, e.Component}
	if e.Operation != "" {
		fields = append(fields, e.Operation)
	}
	if e.Message != "" {
		fields = append(fields, e.Message)
	}
	if e.HTTPStatus != 0 {
		fields = append(fields, fmt.Sprintf("HTTP %d", e.HTTPStatus))
	}
	if !e.RetryAt.IsZero() {
		fields = append(fields, "retry "+e.RetryAt.Local().Format("15:04:05"))
	}
	if e.Layer != "" {
		fields = append(fields, string(e.Layer))
	}
	if e.Cached {
		fields = append(fields, "cached")
	}
	return tableText(strings.Join(fields, " · "))
}

func (m *model) drawLogs(b uv.Screen) {
	w, h := m.width, m.height
	if w < 1 || h < 1 {
		return
	}
	m.chromeLine(b, 0, 0, w, m.chrome().PaneTitle("logs", w, false))
	mode := "live"
	if !m.logs.follow {
		mode = "paused"
	}
	if m.logs.dropped > 0 {
		mode += fmt.Sprintf(" · dropped %d", m.logs.dropped)
	}
	if w > len(mode)+7 {
		m.line(b, w-len(mode), 0, len(mode), mode, m.palette.Subtle)
	}
	if h > 1 {
		m.chromeLine(b, 0, 1, w, m.chrome().Rule("", w, false))
	}
	switch {
	case m.logs.err != "":
		m.line(b, 0, 2, w, m.logs.err, m.palette.Warning)
	case len(m.logs.entries) == 0:
		m.line(b, 0, 2, w, "no runtime logs yet", m.palette.Subtle)
	default:
		// Rendering must not mutate the scroll state.
		start := m.logs.offset
		if m.logs.follow {
			start = m.logsMaxOffset()
		} else {
			start = max(0, min(start, m.logsMaxOffset()))
		}
		for i := start; i < len(m.logs.entries) && i-start < m.logsRows(); i++ {
			e := m.logs.entries[i]
			color := m.palette.Fg
			switch strings.ToLower(e.Level) {
			case overlayError:
				color = m.palette.Error
			case "warn", "warning":
				color = m.palette.Warning
			}
			m.line(b, 0, 2+i-start, w, logRow(e), color)
		}
	}
	if h > 2 {
		m.line(b, 0, h-1, w, "d / Esc / Backspace back · j/k scroll · PgUp/PgDown page · Home top · End follow", m.palette.Subtle)
	}
}
