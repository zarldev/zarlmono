package ui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

func (m *Model) mouseWheel(event tea.MouseWheelMsg) {
	if m.quitting || m.width < 28 || m.height < 10 || m.overlay != "" || m.state.QR != "" || m.picker != nil {
		return
	}
	mouse := event.Mouse()
	var direction int
	switch mouse.Button {
	case tea.MouseWheelUp:
		direction = -1
	case tea.MouseWheelDown:
		direction = 1
	default:
		return
	}

	// The sidebar can remain visible beside an expanded (non-fullscreen) photo.
	// In narrow layouts it occupies the whole body only while the list is shown.
	sidebarWidth := 0
	if m.width >= 76 && !m.fullscreen {
		sidebarWidth = min(32, max(24, m.width/4))
	} else if m.focus == focusChats && !m.imageOpen {
		sidebarWidth = m.width
	}
	if mouse.X >= 0 && mouse.X < sidebarWidth && mouse.Y > m.contentTop() && mouse.Y < m.sidebarBottom() {
		start, _ := m.sidebarWindow(m.sidebarHeight())
		m.sidebarStart = start + direction
		m.sidebarScrolled = true
		m.sidebarWindow(m.sidebarHeight()) // clamp before media scheduling and rendering
		return
	}

	x, y, width, height, visible := m.timelineGeometry()
	if !visible || mouse.X < x || mouse.X >= x+width || mouse.Y < y || mouse.Y >= y+height {
		return
	}
	timeline := m.timelineLayout(width, height)
	last := max(0, len(timeline.lines)-height)
	m.timelineStart = max(0, min(last, timeline.start+3*direction))
	m.timelineScrolled = true
	m.timelineFollowTail = m.timelineStart == last
	m.rememberTimelinePosition(timeline)
}

// mouseClick transfers focus and selection only within rendered pane content.
func (m *Model) mouseClick(event tea.MouseClickMsg) tea.Cmd {
	if m.quitting || m.width < 28 || m.height < 10 || m.overlay != "" || m.state.QR != "" || m.picker != nil || event.Button != tea.MouseLeft {
		return nil
	}
	sidebarWidth := 0
	if m.width >= 76 && !m.fullscreen {
		sidebarWidth = min(32, max(24, m.width/4))
	} else if m.focus == focusChats && !m.imageOpen {
		sidebarWidth = m.width
	}
	if event.X >= 0 && event.X < sidebarWidth && event.Y > m.contentTop() && event.Y < m.sidebarBottom() {
		start, end := m.sidebarWindow(m.sidebarHeight())
		row := event.Y - (m.contentTop() + 2)
		if m.imageOpen {
			m.clearImage()
			m.status = ""
		}
		m.focus = focusChats
		if row >= 0 && row%3 < 2 {
			index := start + row/3
			if index < end {
				m.selectChat(index)
				m.sidebarStart, m.sidebarScrolled = start, true
			}
		}
		return nil
	}
	x, y, width, height, visible := m.timelineGeometry()
	if m.imageOpen {
		if m.fullscreen {
			x, width = 0, m.width
		}
		if event.X >= x && event.X < x+width && event.Y >= y && event.Y < y+height {
			m.clearImage()
			m.status = ""
		}
		return nil // never click through to an inline attachment underneath
	}
	if !visible || event.X < x || event.X >= x+width || event.Y < y || event.Y >= y+height {
		return nil
	}
	m.focus = focusTimeline
	timeline := m.timelineLayout(width, height)
	row := timeline.start + event.Y - y
	for i, sender := range timeline.senders {
		end := len(timeline.lines)
		if i+1 < len(timeline.senders) {
			end = timeline.senders[i+1].start
		}
		if row >= sender.start && row < end-1 {
			m.selectedMessage = i
			m.messageID = sender.message.ID
			m.timelineScrolled, m.timelineFollowTail = true, false
			m.rememberTimelinePosition(timeline)
			if m.mediaHit(timeline, event.X-x, row, width) {
				if sender.message.Video {
					return m.playVideo()
				}
				return m.loadImage()
			}
			return nil
		}
	}
	return nil
}

// mediaHit uses the same cell geometry as painting, including cropped previews.
// Pending photo/video placeholders use their reserved box until pixels are available.
func (m *Model) mediaHit(t timeline, column, row, width int) bool {
	for _, span := range t.media {
		if span.message.Video && row == span.start+span.rows && column >= messageIndent && column < messageIndent+ansi.StringWidth(videoLabel(span.message)) {
			return true
		}
		cols, rows := min(40, max(1, width-messageIndent-1)), span.rows
		if p := m.previews[mediaKey(span.message)]; p.img != nil {
			cols, rows = termimage.Cells(p.width, p.height, cols, rows)
		}
		if column >= messageIndent && column < messageIndent+cols && row >= span.start && row < span.start+rows {
			return true
		}
	}
	return false
}

// Preserve the visible message and its intra-message row when older messages
// are evicted, edited, or inserted. If the anchor disappears, keep the clamped
// row position and establish a new anchor in the remaining history.
func (m *Model) anchoredTimelineStart(t timeline) int {
	for i, sender := range t.senders {
		if sender.message.ID != m.timelineAnchor {
			continue
		}
		end := len(t.lines)
		if i+1 < len(t.senders) {
			end = t.senders[i+1].start
		}
		return sender.start + min(m.timelineAnchorRow, max(0, end-sender.start-1))
	}
	return m.timelineStart
}

func (m *Model) rememberTimelinePosition(t timeline) {
	m.timelineAnchor, m.timelineAnchorRow = "", 0
	for _, sender := range t.senders {
		if sender.start > m.timelineStart {
			break
		}
		m.timelineAnchor = sender.message.ID
		m.timelineAnchorRow = m.timelineStart - sender.start
	}
}
