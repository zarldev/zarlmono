package ui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

type avatarEntry struct {
	picture   preview
	state     chat.MediaState
	attempted bool
}
type avatarResult struct {
	generation uint64
	id         string
	result     chat.MediaResult
	err        error
}

func (m *Model) senderIdentity(msg chat.Message) string {
	if msg.Mine {
		return "self"
	}
	if msg.SenderID != "" {
		return msg.SenderID
	}
	for _, c := range m.state.Chats {
		if c.ID == msg.ChatID && !c.Group {
			return msg.ChatID
		}
	}
	return ""
}
func (m *Model) sidebarWindow(height int) (int, int) {
	count := max(1, (height-2)/3)
	start := max(0, m.selected-count+1)
	if m.sidebarScrolled {
		capacity := max(1, (height-1)/3)
		m.sidebarStart = max(0, min(m.sidebarStart, max(0, len(m.chats)-capacity)))
		start = m.sidebarStart
	}
	end := start
	for end < len(m.chats) && (end-start)*3+3 < height {
		end++
	}
	return start, end
}
func (m *Model) avatarRequests() []chat.MediaRef {
	var refs []chat.MediaRef
	seen := make(map[string]bool)
	add := func(id, chatID string) {
		if id != "" && !seen[id] && len(refs) < 48 {
			seen[id] = true
			refs = append(refs, chat.MediaRef{Kind: chat.Avatar, PersonID: id, ChatID: chatID})
		}
	}
	if m.overlay != "" || m.state.QR != "" {
		return nil
	}
	if m.current != "" {
		add(m.current, m.current)
	}
	if (m.width >= 76 && !m.fullscreen) || (m.width < 76 && m.focus == focusChats) {
		start, end := m.sidebarWindow(m.sidebarHeight())
		for i := start; i < end; i++ {
			add(m.chats[i].ID, m.chats[i].ID)
		}
	}
	_, _, width, height, visible := m.timelineGeometry()
	if visible {
		t := m.timelineLayout(width, height)
		for _, sender := range t.senders {
			if sender.start+2 > t.start && sender.start < t.end {
				add(m.senderIdentity(sender.message), sender.message.ChatID)
			}
		}
	}
	return refs
}
func (m *Model) prepareAvatars() tea.Cmd {
	if m.quitting {
		return nil
	}
	refs := m.avatarRequests()
	wanted := make(map[string]bool, len(refs))
	for _, ref := range refs {
		wanted[ref.PersonID] = true
	}
	if m.avatarPending != "" {
		if !wanted[m.avatarPending] {
			m.cancelAvatars()
		}
		return nil
	}
	for _, ref := range refs {
		entry := m.avatars[ref.PersonID]
		next := entry.state.NextCheck
		if !entry.state.Problem.RetryAt.IsZero() {
			next = entry.state.Problem.RetryAt
		}
		if entry.attempted && (next.IsZero() || time.Now().Before(next)) {
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		m.cancelAvatar = cancel
		m.avatarPending = ref.PersonID
		generation := m.avatarGeneration
		backend := m.backend
		query := chat.MediaQuery{Policy: chat.PreferLocal}
		if !m.state.Connected {
			query.Policy = chat.LocalOnly
		}
		return func() tea.Msg {
			result, err := backend.Get(ctx, ref, query)
			return avatarResult{generation, ref.PersonID, result, err}
		}
	}
	return nil
}
func (m *Model) cancelAvatars() {
	m.avatarGeneration++
	if m.cancelAvatar != nil {
		m.cancelAvatar()
		m.cancelAvatar = nil
	}
	m.avatarPending = ""
}
func (m *Model) acceptAvatar(msg avatarResult) {
	if msg.generation != m.avatarGeneration {
		return
	}
	if m.cancelAvatar != nil {
		m.cancelAvatar()
		m.cancelAvatar = nil
	}
	m.avatarPending = ""
	entry := avatarEntry{state: msg.result.State, attempted: true}
	if msg.result.HasAsset() {
		entry.picture = assetPreview("avatar:"+msg.id, msg.result.Asset)
	}
	if msg.err != nil {
		entry.state.Problem.RetryAt = time.Now().Add(time.Minute)
	}
	if len(m.avatars) >= 96 {
		wanted := make(map[string]bool)
		for _, ref := range m.avatarRequests() {
			wanted[ref.PersonID] = true
		}
		for id := range m.avatars {
			if !wanted[id] {
				delete(m.avatars, id)
				break
			}
		}
	}
	m.avatars[msg.id] = entry
}
func initials(name string) string {
	var out []rune
	for _, word := range strings.Fields(chat.Safe(name)) {
		for _, r := range word {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return ansi.Truncate(string(out), 2, "")
}
func (m *Model) avatarRows(id, name, role string, x, y, clipTop, clipBottom int) []string {
	p := m.avatars[id].picture
	if p.img != nil && m.output != nil {
		instance := termimage.ID([]byte(fmt.Sprintf("avatar:%s:%d", role, p.id)))
		m.paintPicture(p, instance, x, y, 4, 2, clipTop, clipBottom)
		return []string{avatarBlankRow, avatarBlankRow}
	}
	if p.img != nil && !m.style.Plain {
		return termimage.Fallback(p.img, 4, 2)
	}
	return initialsTile(id, name, m.style.Plain)
}
func (m *Model) drawSenderAvatar(t *timeline, sender senderSpan, x, y, width, height int) {
	if sender.start+2 <= t.start || sender.start >= t.end {
		return
	}
	id := m.senderIdentity(sender.message)
	rows := m.avatarRows(id, sender.message.Sender, "message:"+mediaKey(sender.message), x+2, y+sender.start-t.start, y, y+height)
	for i, row := range rows {
		at := sender.start + i
		if at < 0 || at >= len(t.lines) {
			continue
		}
		line := fit(t.lines[at], width)
		t.lines[at] = ansi.Truncate(line, 2, "") + row + ansi.Cut(line, 6, width)
	}
}
