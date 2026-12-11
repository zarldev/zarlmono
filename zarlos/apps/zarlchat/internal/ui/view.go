package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = ansi.Truncate(s, width, "")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}
func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " ") }

// View renders snapshots only. It never performs network, filesystem or account
// operations. Published graphics are emitted solely by the terminal writer.
func (m *Model) View() tea.View {
	w, h := m.width, m.height
	v := tea.View{AltScreen: true, MouseMode: tea.MouseModeCellMotion, WindowTitle: "zarlchat · WhatsApp"}
	if m.options.Demo {
		v.WindowTitle = "zarlchat · offline demo"
	}
	m.frameImages = nil
	defer func() {
		if m.output != nil {
			m.output.publishImages(m.frameImages)
		}
	}()
	if w < 28 || h < 10 {
		v.Content = fit("zarlchat · enlarge terminal", w)
		return v
	}
	rows := make([]string, h)
	for i := range rows {
		rows[i] = strings.Repeat(" ", w)
	}
	m.drawHeader(rows)
	if (m.overlay != "" || m.state.QR != "") && m.picker == nil {
		m.drawOverlay(rows)
		rows[h-1] = m.statusRow()
		v.Content = strings.Join(rows, "\n")
		return v
	}
	if m.picker != nil {
		panel := m.picker.LinesWithStyle(w-4, h-5, m.style)
		for i, line := range panel {
			rows[i+2] = fit("  "+line, w)
		}
		rows[h-1] = m.statusRow()
		v.Content = strings.Join(rows, "\n")
		return v
	}
	top := m.contentTop()
	_, _, _, bodyH, _ := m.timelineGeometry()
	sidebar := min(32, max(24, w/4))
	showSidebar := w >= 76
	if !showSidebar {
		sidebar = 0
	}
	x, rightW := 0, w
	if showSidebar {
		x = sidebar + 2
		rightW = w - x
	}
	if m.imageOpen && m.fullscreen {
		showSidebar = false
		sidebar = 0
		x = 0
		rightW = w
	}
	sidebarHeight := m.sidebarHeight()
	if !showSidebar && m.focus == focusChats && !m.imageOpen {
		left := m.chatRows(w, sidebarHeight)
		for i, line := range left {
			rows[top+i] = fit(line, w)
		}
	} else {
		if showSidebar {
			left := m.chatRows(sidebar, sidebarHeight)
			for i := range sidebarHeight {
				rows[top+i] = fit(left[i], sidebar) + m.palette.Border.On("│ ") + strings.Repeat(" ", rightW)
			}
		}
		setRight := func(y int, s string) {
			prefix := ""
			if showSidebar {
				prefix = ansi.Truncate(rows[y], x, "")
			}
			rows[y] = prefix + fit(s, rightW)
		}
		setRight(top, m.paneTitle("messages", rightW, m.focus == focusTimeline || m.imageOpen))
		if m.imageOpen {
			m.drawImage(rows, x, top+1, rightW, bodyH, showSidebar)
		} else {
			timeline := m.timelineRows(rightW, bodyH)
			for i, line := range timeline {
				setRight(top+1+i, line)
			}
		}
	}
	m.drawSelectedChat(rows)
	rows[m.selectionTop()-1] = m.style.Rule("", w, m.focus == focusCompose || m.focus == focusSearch)
	draft := m.drafts[m.current]
	if m.focus == focusSearch {
		rows[h-3] = fit(m.palette.Primary.On(" / ")+m.filter+"▏", w)
	} else {
		label := " "
		if m.current == "" {
			label = " select a conversation to reply"
		}
		content := string(draft.text)
		if m.focus == focusCompose {
			content = string(draft.text[:draft.cursor]) + "▏" + string(draft.text[draft.cursor:])
		}
		content = strings.ReplaceAll(content, "\n", " ↵ ")
		room := max(1, w-ansi.StringWidth(label)-1)
		if ansi.StringWidth(content) > room {
			r := []rune(content)
			for len(r) > 0 && ansi.StringWidth(string(r)) > room-1 {
				r = r[1:]
			}
			content = "…" + string(r)
		}
		rows[h-3] = fit(label+m.palette.Fg.On(content), w)
	}
	rows[h-1] = m.statusRow()
	v.Content = strings.Join(rows, "\n")
	return v
}

// statusRow anchors connection state at bottom-right, with diagnostics to its left.
func (m *Model) statusRow() string {
	status := m.status
	if status == "" && !m.state.Connected && !m.options.Demo {
		status = m.state.Status
	}
	colour, prefix := m.palette.Subtle, " "
	if m.statusError {
		colour, prefix = m.palette.Error, " ! "
	}
	message := ""
	if status != "" {
		message = colour.On(prefix + oneLine(status))
	}
	return m.style.Status(message, " "+m.connectionIcon(), m.width)
}
func (m *Model) paneTitle(title string, width int, focused bool) string {
	if focused {
		title += " [active]"
	}
	return m.style.PaneTitle(title, width, focused)
}
func (m *Model) chatRows(width, height int) []string {
	rows := make([]string, height)
	for i := range rows {
		rows[i] = strings.Repeat(" ", width)
	}
	label := "conversations"
	if m.filter != "" {
		label = "/ " + m.filter
	}
	rows[0] = m.paneTitle(label, width, !m.imageOpen && (m.focus == focusChats || m.focus == focusSearch))
	if len(m.chats) == 0 {
		return rows
	}
	start, end := m.sidebarWindow(height)
	top := m.contentTop()
	for i := start; i < end; i++ {
		c := m.chats[i]
		row := 2 + (i-start)*3
		marker := m.style.Marker(i == m.selected, false)
		unread := ""
		if c.Unread > 0 {
			unread = m.palette.Success.On(fmt.Sprintf(" %d", c.Unread))
		}
		avatar := m.avatarRows(c.ID, c.Name, "sidebar:"+c.ID, 2, top+row, top, min(top+height, m.sidebarBottom()))
		nameWidth := max(1, width-8-ansi.StringWidth(unread))
		// Keep resource/identity colors inside the avatar; selection styles only
		// the surrounding text cells, never the prepared picture or initials tile.
		selected := i == m.selected
		focused := !m.imageOpen && (m.focus == focusChats || m.focus == focusSearch)
		rows[row] = m.selection(marker, 2, selected, focused) + avatar[0] + m.selection("  "+m.palette.Fg.On(ansi.Truncate(c.Name, nameWidth, "…"))+unread, max(0, width-6), selected, focused)
		rows[row+1] = m.selection("  ", 2, selected, focused) + avatar[1] + m.selection("  "+m.palette.Muted.On(ansi.Truncate(oneLine(c.Preview), max(1, width-8), "…")), max(0, width-6), selected, focused)
	}
	return rows
}
func (m *Model) drawOverlay(rows []string) {
	w, h := m.width, m.height
	lines := []string{}
	switch m.overlay {
	case overlayConnect:
		lines = []string{"Connect WhatsApp", "", "This uses whatsmeow, an unofficial WhatsApp client.", "Protocol changes or account restrictions can break access.", "", "Link a separate companion device; ZapZap is untouched.", "Session keys, contacts, history and cached media stay in your private profile.", "The session database is NOT encrypted at rest. Protect your disk.", "Media uses a bounded local cache; profile-picture privacy is respected.", "", "Enter: accept and connect    Esc: cancel"}
		if w < 76 || h < 18 {
			lines = []string{"Connect WhatsApp", "", "Enlarge to 76 × 18 to read the consent notice.", "Connection is disabled until the notice fits."}
		}
	case "help":
		lines = []string{"zarlchat · keyboard", "", "Tab / Shift-Tab   toggle conversations and history", "j/k or ↑/↓       move chats or messages", "PageUp/PageDown   move eight chats/messages", "Home / End        first/latest message in timeline", "/                 filter conversations locally", "Enter             open composer from chats or history", "Enter in input    send the composed message", "v                 view selected photo or play video", "i / f             open the selected photo (alias for v)", "f in photo        toggle fullscreen", "Esc               close photo / cancel playback / leave input", "Esc when offline  pause automatic reconnect while browsing", "c                 connect or link a fresh account", "Alt-Enter         newline in composer", "Ctrl-Q / Ctrl-C   quit and disconnect", "", "Media and avatars use one local-first cache-backed Get flow.", "Linked accounts resume on startup and after network loss; no daemon.", "Calls, uploads, audio, documents and stickers are not yet supported."}
		lines = append(lines[:2], append([]string{"Left click        select chats/messages; inline photos open, videos play", "Click in photo    close viewer and return to history", "r while browsing  retry earlier phone history/reaction refresh (best effort)", "Wheel over pane   scroll history or conversations without changing focus/selection", "Ctrl-T            theme picker · ↑/↓ preview · Tab scope · Enter save · r inherit · Esc cancel", "Connection: ● connected · ○ offline · ◇ demo"}, lines[2:]...)...)
	case overlayPairing:
		lines = []string{"Link WhatsApp", "", m.state.Status, "", "Scan with your phone: WhatsApp → Linked devices → Link a device.", "Esc cancels. Do not share screenshots of the pairing QR."}
	}
	if m.state.QR != "" {
		lines = []string{"Link WhatsApp · scan with your phone", ""}
		if len(m.qrRows) > 0 && ansi.StringWidth(m.qrRows[0])+4 <= w && len(m.qrRows)+7 <= h {
			lines = append(lines, m.qrRows...)
			lines = append(lines, "", "Linked devices → Link a device · Esc cancels")
		} else {
			lines = append(lines, "Enlarge the terminal to display the QR without clipping.", fmt.Sprintf("Need at least %d columns × %d rows.", qrWidth(m.qrRows)+4, len(m.qrRows)+7))
		}
	}
	for i, line := range lines {
		if i+3 >= h-1 {
			break
		}
		style := m.palette.Fg
		if i == 0 {
			style = m.palette.Primary
		}
		if strings.Contains(line, "\x1b[") {
			rows[i+3] = fit("  "+line, w)
		} else {
			rows[i+3] = fit(style.On("  "+line), w)
		}
	}
}
func qrWidth(rows []string) int {
	if len(rows) == 0 {
		return 0
	}
	return ansi.StringWidth(rows[0])
}
func (m *Model) drawImage(rows []string, x, y, width, height int, sidebar bool) {
	set := func(row int, s string) {
		prefix := ""
		if sidebar {
			prefix = ansi.Truncate(rows[row], x, "")
		}
		rows[row] = prefix + fit(s, width)
	}
	if m.picture == nil {
		set(y, m.palette.Subtle.On(" Loading image…"))
		return
	}
	w, h := m.pictureWidth, m.pictureHeight
	cols, count := termimage.Cells(w, h, max(1, width-4), max(1, height-2))
	left := x + max(0, (width-cols)/2)
	p := preview{png: m.picturePNG, img: m.picture, id: m.pictureID, width: w, height: h, frame: m.pictureFrame}
	if m.paintPicture(p, p.id, left, y, cols, count, y, y+height) {
	} else {
		preview := termimage.Fallback(m.picture, cols, count)
		for i, line := range preview {
			set(y+i, strings.Repeat(" ", max(0, left-x))+line)
		}
	}
	if y+count < min(y+height, m.selectionTop()) {
		set(y+count, m.palette.Muted.On(fmt.Sprintf(" %d × %d  ·  f fullscreen  ·  click / Esc back", m.pictureWidth, m.pictureHeight)))
	}
}
