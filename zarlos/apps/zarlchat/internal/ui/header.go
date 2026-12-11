package ui

import (
	_ "embed"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

//go:embed logo.txt
var logoLarge string

// Header height is shared by text layout, thumbnails and full-image placement.
func (m *Model) headerLines() []string {
	if m.overlay != "" || m.state.QR != "" || m.fullscreen {
		return nil
	}
	return m.style.Logo(logoLarge, m.width, m.height-10)
}
func (m *Model) contentTop() int   { return max(1, len(m.headerLines())) }
func (m *Model) selectionTop() int { return m.height - 5 }
func (m *Model) connectionIcon() string {
	return m.style.Connection(m.state.Connected, m.options.Demo)
}
func (m *Model) drawHeader(rows []string) {
	lines := m.headerLines()
	if len(lines) == 0 {
		rows[0] = m.style.Rule("", m.width, false)
		return
	}
	copy(rows, lines)
}

// The selected-chat card mirrors the player's selection preview: identity and
// artwork sit directly above the input, not in a second header above the logo.
func (m *Model) drawSelectedChat(rows []string) {
	name, kind := "your conversations", "select a chat"
	if len(m.chats) > 0 && m.selected >= 0 && m.selected < len(m.chats) {
		name = m.chats[m.selected].Name
		kind = "private chat"
		if m.chats[m.selected].Group {
			kind = "group"
		}
	}
	top := m.selectionTop()
	available := max(0, m.width-6)
	rows[top] = fit(strings.Repeat(" ", 6)+m.style.Strip(name, "", available), m.width)
	rows[top+1] = fit(strings.Repeat(" ", 6)+m.palette.Subtle.On(kind), m.width)
	for i, line := range m.avatarRows(m.current, name, "selection:"+m.current, 0, top, top, top+2) {
		rows[top+i] = line + ansi.Cut(fit(rows[top+i], m.width), 4, m.width)
	}
}
