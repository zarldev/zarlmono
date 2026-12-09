package ui

import (
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

const messageIndent = 8

type preview struct {
	source, png, frame string
	img                image.Image
	id                 uint32
	width, height      int
	full               bool
	state              chat.MediaState
}
type previewResult struct {
	generation  uint64
	key, source string
	result      chat.MediaResult
	err         error
}
type mediaSpan struct {
	message     chat.Message
	start, rows int
}
type senderSpan struct {
	message chat.Message
	start   int
}
type timeline struct {
	lines      []string
	media      []mediaSpan
	senders    []senderSpan
	start, end int
}

func mediaKey(m chat.Message) string { return m.ChatID + "\x00" + m.ID }
func messageRef(m chat.Message, previewOnly bool) chat.MediaRef {
	kind := chat.Photo
	if m.Video {
		kind = chat.Video
		if previewOnly {
			kind = chat.Poster
		}
	}
	return chat.MediaRef{Kind: kind, ChatID: m.ChatID, MessageID: m.ID}
}
func assetPreview(key string, a chat.Asset) preview {
	p := preview{png: a.Data, img: a.Fallback, width: a.Width, height: a.Height, id: termimage.ID([]byte(key + a.Data)), full: true}
	p.frame = termimage.Transmit([]byte(p.png), p.id)
	return p
}
func (m *Model) timelineLayout(width, height int) timeline {
	t := timeline{}
	selectedStart, selectedEnd := 0, 0
	indent := strings.Repeat(" ", messageIndent)
	for i, msg := range m.messages {
		t.senders = append(t.senders, senderSpan{msg, len(t.lines)})
		marker := "  "
		if i == m.selectedMessage {
			marker = m.style.Marker(true, false)
			selectedStart = len(t.lines)
		}
		nameColor := m.palette.Fg
		if msg.Mine {
			nameColor = m.palette.Primary
		}
		heading := nameColor.On(marker+strings.Repeat(" ", messageIndent-2)+msg.Sender) + m.palette.Muted.On("  "+msg.At.Format("15:04"))
		if msg.Mine && msg.Status != "" {
			c := m.palette.Subtle
			switch msg.Status {
			case "read", "delivered":
				c = m.palette.Success
			case "sending", "uncertain":
				c = m.palette.Warning
			}
			heading += c.On("  · " + msg.Status)
		}
		t.lines = append(t.lines, m.selection(ansi.Truncate(heading, width, "…"), width, i == m.selectedMessage, m.focus == focusTimeline || m.imageOpen))
		if msg.Image || msg.Video {
			rows := min(8, max(2, height-4))
			t.media = append(t.media, mediaSpan{msg, len(t.lines), rows})
			for range rows {
				t.lines = append(t.lines, "")
			}
			if msg.Video {
				t.lines = append(t.lines, m.palette.Subtle.On(indent+videoLabel(msg)))
			}
		}
		for _, line := range strings.Split(ansi.Hardwrap(msg.Text, max(1, width-messageIndent-1), true), "\n") {
			t.lines = append(t.lines, m.palette.Fg.On(indent+line))
		}
		if summary := reactionSummary(msg.Reactions); summary != "" {
			for _, line := range strings.Split(ansi.Hardwrap(summary, max(1, width-messageIndent-1), true), "\n") {
				t.lines = append(t.lines, m.palette.Subtle.On(indent+line))
			}
		}
		t.lines = append(t.lines, "")
		if i == m.selectedMessage {
			selectedEnd = len(t.lines)
		}
	}
	switch {
	case m.timelineScrolled && !m.timelineFollowTail:
		m.timelineStart = max(0, min(m.anchoredTimelineStart(t), max(0, len(t.lines)-height)))
		m.rememberTimelinePosition(t)
	case m.timelineScrolled || m.messageID == "":
		m.timelineStart = max(0, len(t.lines)-height)
	default:
		m.timelineStart = min(m.timelineStart, max(0, len(t.lines)-height))
		if selectedStart < m.timelineStart {
			m.timelineStart = selectedStart
		} else if selectedEnd > m.timelineStart+height {
			m.timelineStart = selectedEnd - height
			if selectedEnd-selectedStart > height {
				m.timelineStart = selectedStart
			}
		}
	}
	t.start = m.timelineStart
	t.end = min(len(t.lines), t.start+height)
	return t
}
func duration(seconds uint32) string { return fmt.Sprintf("%d:%02d", seconds/60, seconds%60) }

func videoLabel(message chat.Message) string {
	label := "▶ video"
	if message.Duration > 0 {
		label += " · " + duration(message.Duration)
	}
	return label
}
func (m *Model) timelineGeometry() (int, int, int, int, bool) {
	top := m.contentTop()
	x := 0
	width := m.width
	y := top + 1
	height := max(1, m.selectionTop()-top-2)
	if m.width >= 76 {
		x = min(32, max(24, m.width/4)) + 2
		width -= x
	}
	visible := m.width >= 28 && m.height >= 10 && m.overlay == "" && m.state.QR == "" && !m.imageOpen && (m.width >= 76 || m.focus != focusChats)
	return x, y, width, height, visible
}

// Embedded pixels are a temporary local preview only. Every visible photo/poster
// is enriched through the same Get path used by Enter, with service-owned retry.
func (m *Model) preparePreviews() tea.Cmd {
	_, _, width, height, visible := m.timelineGeometry()
	if !visible || m.quitting {
		if m.previewPending != "" {
			m.cancelPreviews()
		}
		return nil
	}
	t := m.timelineLayout(width, height)
	wanted := make(map[string]bool)
	for _, span := range t.media {
		if span.start+span.rows <= t.start || span.start >= t.end || len(wanted) >= 16 {
			continue
		}
		key := mediaKey(span.message)
		wanted[key] = true
		p, ok := m.previews[key]
		if ok && (p.full || p.source == span.message.Thumbnail) {
			continue
		}
		if span.message.Thumbnail != "" {
			if img, err := chat.DecodeThumbnail(span.message.Thumbnail); err == nil {
				b := img.Bounds()
				p = assetPreview(key, chat.Asset{Data: span.message.Thumbnail, Fallback: img, Width: b.Dx(), Height: b.Dy()})
				p.full = false
				p.source = span.message.Thumbnail
				m.storePreview(key, p)
			}
		}
	}
	valid := make(map[string]bool)
	for _, msg := range m.messages {
		if msg.Image || msg.Video {
			valid[mediaKey(msg)] = true
		}
	}
	for key := range m.previews {
		if !valid[key] {
			delete(m.previews, key)
		}
	}
	if m.previewPending != "" {
		if !wanted[m.previewPending] {
			m.cancelPreviews()
		}
		return nil
	}
	for _, span := range t.media {
		key := mediaKey(span.message)
		if !wanted[key] {
			continue
		}
		p := m.previews[key]
		if p.full || (!p.state.Problem.RetryAt.IsZero() && time.Now().Before(p.state.Problem.RetryAt)) {
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		m.cancelPreview = cancel
		m.previewPending = key
		generation := m.previewGeneration
		backend := m.backend
		msg := span.message
		return func() tea.Msg {
			result, err := backend.Get(ctx, messageRef(msg, true), chat.MediaQuery{Policy: chat.PreferLocal})
			return previewResult{generation, key, msg.Thumbnail, result, err}
		}
	}
	return nil
}
func (m *Model) cancelPreviews() {
	m.previewGeneration++
	if m.cancelPreview != nil {
		m.cancelPreview()
		m.cancelPreview = nil
	}
	m.previewPending = ""
}
func (m *Model) acceptPreview(msg previewResult) {
	if msg.generation != m.previewGeneration {
		return
	}
	if m.cancelPreview != nil {
		m.cancelPreview()
		m.cancelPreview = nil
	}
	m.previewPending = ""
	p := m.previews[msg.key]
	if msg.result.HasAsset() {
		p = assetPreview(msg.key, msg.result.Asset)
	}
	p.source = msg.source
	p.state = msg.result.State
	if msg.err != nil {
		p.state.Problem = chat.MediaError{Code: "cancelled", RetryAt: time.Now().Add(time.Minute)}
	}
	if !msg.result.HasAsset() && p.state.Problem.RetryAt.IsZero() {
		p.state.Problem.RetryAt = time.Now().Add(5 * time.Minute)
	}
	m.storePreview(msg.key, p)
}

// paintPicture uses source-pixel cropping even at viewport edges. Native-capable
// terminals never fall back to block art just because part of a card is clipped.
func (m *Model) paintPicture(p preview, id uint32, x, y, cols, rows, clipTop, clipBottom int) bool {
	if m.output == nil || p.img == nil {
		return false
	}
	top, bottom := max(y, clipTop), min(y+rows, clipBottom)
	if top >= bottom {
		return true
	}
	w, h := p.width, p.height
	if w <= 0 || h <= 0 {
		b := p.img.Bounds()
		w, h = b.Dx(), b.Dy()
	}
	source := image.Rect(0, (top-y)*h/rows, w, max((top-y)*h/rows+1, (bottom-y)*h/rows))
	frame := p.frame
	if id != p.id {
		frame = termimage.Transmit([]byte(p.png), id)
	}
	m.frameImages = append(m.frameImages, imageCommand{id, frame, termimage.CropPlacement(x, top, cols, bottom-top, id, source)})
	return true
}
func (m *Model) timelineRows(width, height int) []string {
	result := make([]string, height)
	if len(m.messages) == 0 {
		return result
	}
	t := m.timelineLayout(width, height)
	x, y, _, _, _ := m.timelineGeometry()
	for _, span := range t.media {
		if span.start+span.rows <= t.start || span.start >= t.end {
			continue
		}
		p := m.previews[mediaKey(span.message)]
		if p.img == nil {
			label := "Photo"
			if span.message.Video {
				label = "▶ Video"
			}
			if m.previewPending == mediaKey(span.message) {
				label += " · loading…"
			}
			t.lines[span.start] = m.palette.Subtle.On(strings.Repeat(" ", messageIndent) + label)
			continue
		}
		cols, rows := termimage.Cells(p.width, p.height, min(40, max(1, width-messageIndent-1)), span.rows)
		if !m.paintPicture(p, p.id, x+messageIndent, y+span.start-t.start, cols, rows, y, y+height) {
			for i, line := range termimage.Fallback(p.img, cols, rows) {
				t.lines[span.start+i] = strings.Repeat(" ", messageIndent) + line
			}
		}
	}
	for _, sender := range t.senders {
		m.drawSenderAvatar(&t, sender, x, y, width, height)
	}
	copy(result, t.lines[t.start:t.end])
	return result
}

// Update schedules media work after state/input processing, never from View.
func (m *Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(message)
	previewCmd := m.preparePreviews()
	avatarCmd := m.prepareAvatars()
	commands := []tea.Cmd{}
	for _, c := range []tea.Cmd{cmd, previewCmd, avatarCmd} {
		if c != nil {
			commands = append(commands, c)
		}
	}
	if len(commands) == 1 {
		return next, commands[0]
	}
	return next, tea.Batch(commands...)
}
func (m *Model) storePreview(key string, p preview) {
	if _, ok := m.previews[key]; !ok {
		m.previewOrder = append(m.previewOrder, key)
	}
	m.previews[key] = p
	weight := func() int {
		total := 0
		for _, item := range m.previews {
			total += len(item.png) + len(item.frame)
		}
		return total
	}
	for len(m.previewOrder) > 32 || weight() > 128<<20 {
		old := m.previewOrder[0]
		m.previewOrder = m.previewOrder[1:]
		delete(m.previews, old)
	}
}
