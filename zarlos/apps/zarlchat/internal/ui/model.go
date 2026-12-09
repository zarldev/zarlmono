// Package ui presents a keyboard-first chat with catalogue-driven terminal chrome.
package ui

import (
	"context"
	"image"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/skip2/go-qrcode"
	"golang.org/x/term"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/media"
	"github.com/zarldev/zarlmono/zkit/tui/appearance"
	"github.com/zarldev/zarlmono/zkit/tui/chrome"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

const (
	focusChats     = "chats"
	focusTimeline  = "timeline"
	focusCompose   = "compose"
	focusSearch    = "search"
	overlayConnect = "connect"
	overlayPairing = "pairing"
	keyEscape      = "esc"
	keyEnter       = "enter"
	keyTab         = "tab"
	avatarBlankRow = "    "
)

// Options selects offline mode and terminal graphics; it never initiates linking.
type Options struct {
	Demo, NoImages, AutoConnect bool
	Theme                       string // Explicit session override; empty inherits appearance.
	ASCII                       bool   // Applies to new chrome, not received content or image previews.
	Appearance                  *appearance.Store
	Workspace                   string
}

// Model owns UI state. Network work only occurs in explicit commands, not View.
type Model struct {
	ctx                           context.Context
	backend                       chat.Backend
	options                       Options
	palette                       theme.Theme
	style                         chrome.Style
	width, height                 int
	state                         chat.State
	chats                         []chat.Conversation
	current                       string
	selected                      int
	sidebarStart                  int
	sidebarScrolled               bool
	focus                         string
	filter                        string
	drafts                        map[string]editor
	status, overlay               string
	statusError                   bool
	sending                       bool
	messages                      []chat.Message
	selectedMessage               int
	messageID                     string
	timelineStart                 int  // first visible row while browsing history
	timelineScrolled              bool // wheel browsing is independent of keyboard selection
	timelineFollowTail            bool // wheel browsing reached the newest rows
	timelineAnchor                string
	timelineAnchorRow             int
	picture                       image.Image
	picturePNG                    string
	pictureID                     uint32
	pictureWidth, pictureHeight   int
	pictureFrame, pictureGeometry string
	imageOpen, fullscreen         bool
	imageGeneration               uint64
	cancelImage, cancelConnection context.CancelFunc
	cancelRetry                   context.CancelFunc
	retryGeneration               uint64
	cancelHistory                 context.CancelFunc
	historyGeneration             uint64
	historyRequested              map[string]bool
	output                        *imageOutput
	qrCode                        string
	qrRows                        []string
	previews                      map[string]preview
	previewPending                string
	previewOrder                  []string
	quitting                      bool
	previewGeneration             uint64
	cancelPreview                 context.CancelFunc
	initialPreview                tea.Cmd
	frameImages                   []imageCommand
	player                        *media.Player
	cancelVideo                   context.CancelFunc
	videoGeneration               uint64
	videoMessage                  string
	avatars                       map[string]avatarEntry
	avatarPending                 string
	avatarGeneration              uint64
	initialAvatar                 tea.Cmd
	cancelAvatar                  context.CancelFunc
	appearance                    *appearance.Store
	picker                        *appearance.Picker
	pickerOrigin                  theme.Theme
	pickerStatus                  string
	pickerStatusError             bool
	appearanceScope               string
	appearanceTicks               uint8
	appearanceGeneration          uint64
}
type editor struct {
	text   []rune
	cursor int
}
type tickMsg struct{}
type connectResult struct{ err error }
type sendResult struct{ err error }
type imageResult struct {
	generation uint64
	result     chat.MediaResult
	err        error
}
type appearanceResult struct {
	generation uint64
	choice     appearance.Choice
	err        error
}

// New creates an offline-renderable model; Init only schedules local refreshes.
func New(ctx context.Context, backend chat.Backend, options Options) *Model {
	name := options.Theme
	if name == "" {
		name = appearance.DefaultTheme
	}
	scope := "session"
	var diagnostic error
	if options.Theme == "" && options.Appearance != nil {
		choice, err := options.Appearance.Resolve(ctx, "zarlchat", options.Workspace)
		name, scope, diagnostic = choice.Name, choice.Scope, err
	}
	p, ok := theme.ByName(name)
	if !ok {
		p = theme.DarkDefault()
	}
	plain := os.Getenv("NO_COLOR") != ""
	if plain {
		p = theme.Theme{Name: p.Name}
	}
	m := &Model{ctx: ctx, backend: backend, options: options, appearance: options.Appearance, appearanceScope: scope, palette: p, style: chrome.Style{Theme: p, ASCII: options.ASCII, Plain: plain}, width: 100, height: 30, focus: focusChats, drafts: make(map[string]editor), previews: make(map[string]preview), avatars: make(map[string]avatarEntry), historyRequested: make(map[string]bool), player: media.New(ctx, "mpv")}
	if diagnostic != nil {
		m.status, m.statusError = "appearance: "+diagnostic.Error(), true
	}
	m.refresh()
	m.initialPreview = m.preparePreviews()
	m.initialAvatar = m.prepareAvatars()
	return m
}

// Run owns the foreground program context. The caller closes the backend after
// Run returns; cancellation ensures outstanding commands can finish promptly.
func Run(ctx context.Context, backend chat.Backend, options Options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := New(ctx, backend, options)
	defer m.player.Close()
	opts := []tea.ProgramOption{tea.WithContext(ctx)}
	terminal := os.Getenv("TERM") + " " + os.Getenv("TERM_PROGRAM")
	if !options.NoImages && term.IsTerminal(int(os.Stdout.Fd())) && (strings.Contains(terminal, "kitty") || strings.Contains(strings.ToLower(terminal), "ghostty")) {
		m.output = &imageOutput{File: os.Stdout}
		opts = append(opts, tea.WithOutput(m.output))
	}
	_, err := tea.NewProgram(m, opts...).Run()
	return err
}
func tick() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

// Init schedules local refreshes and, when enabled, resumes an existing account.
func (m *Model) Init() tea.Cmd {
	cmd := m.initialPreview
	m.initialPreview = nil
	var resume tea.Cmd
	if source, ok := m.backend.(interface{ Resume(context.Context) error }); ok && m.options.AutoConnect && !m.options.Demo {
		resume = func() tea.Msg { return connectResult{source.Resume(m.ctx)} }
	}
	avatar := m.initialAvatar
	m.initialAvatar = nil
	return tea.Batch(tick(), cmd, avatar, resume)
}
func (m *Model) refresh() {
	previous := m.state
	m.state = m.backend.Snapshot()
	if m.state.MediaVersion != previous.MediaVersion || (m.state.Connected && !previous.Connected) {
		m.cancelAvatars()
		m.avatars = make(map[string]avatarEntry)
		m.cancelPreviews()
		m.previews = make(map[string]preview)
		m.previewOrder = nil
	}
	known := make(map[string]bool, len(m.state.Chats))
	for _, c := range m.state.Chats {
		known[c.ID] = true
	}
	for id := range m.drafts {
		if !known[id] {
			delete(m.drafts, id)
		}
	}
	for id := range m.historyRequested {
		if !known[id] {
			delete(m.historyRequested, id)
		}
	}
	m.chats = nil
	for _, c := range m.state.Chats {
		if strings.Contains(strings.ToLower(c.Name+" "+c.Preview), strings.ToLower(m.filter)) {
			m.chats = append(m.chats, c)
		}
	}
	found := false
	for i, c := range m.chats {
		if c.ID == m.current {
			m.selected = i
			found = true
			break
		}
	}
	if !found {
		m.selected = min(m.selected, max(0, len(m.chats)-1))
		if len(m.chats) > 0 {
			m.selectChat(m.selected)
		} else {
			m.stopHistoryRefresh()
			m.current = ""
			m.messages = nil
		}
	}
	m.messages = m.backend.Messages(m.current)
	if m.messageID != "" {
		foundMessage := false
		for i, msg := range m.messages {
			if msg.ID == m.messageID {
				m.selectedMessage = i
				foundMessage = true
				break
			}
		}
		if !foundMessage {
			m.messageID = ""
			if !m.timelineScrolled {
				m.timelineStart = 0
			}
		}
	} else {
		m.selectedMessage = max(0, len(m.messages)-1)
	}
	m.selectedMessage = min(m.selectedMessage, max(0, len(m.messages)-1))
	if m.cancelVideo != nil {
		valid := false
		for _, message := range m.messages {
			if message.ID == m.videoMessage && message.Video {
				valid = true
				break
			}
		}
		if !valid {
			m.stopVideo()
		}
	}
	if m.imageOpen && (len(m.messages) == 0 || m.messages[m.selectedMessage].ID != m.messageID || !m.messages[m.selectedMessage].Image) {
		if m.imageOpen && (len(m.messages) == 0 || m.messages[m.selectedMessage].ID != m.messageID || !m.messages[m.selectedMessage].Image) {
			m.clearImage()
		}
	}
	if (m.focus == focusTimeline || m.focus == focusCompose) && m.overlay == "" && !m.imageOpen && m.messageID == "" && (!m.timelineScrolled || m.timelineFollowTail) && m.current != "" {
		m.backend.Read(m.current)
	}
	if m.state.QR != m.qrCode {
		m.qrCode = m.state.QR
		m.qrRows = nil
		if m.qrCode != "" {
			if qr, err := qrcode.New(m.qrCode, qrcode.Medium); err == nil {
				m.qrRows = qrLines(qr.Bitmap())
			}
		}
	}
	if m.state.Connected && m.overlay == overlayPairing {
		m.overlay = ""
	}
}
func (m *Model) clearImage() {
	m.imageGeneration++
	if m.cancelImage != nil {
		m.cancelImage()
		m.cancelImage = nil
	}
	m.picture = nil
	m.picturePNG = ""
	m.pictureFrame = ""
	m.pictureGeometry = ""
	m.imageOpen = false
	m.fullscreen = false
}
func (m *Model) selectChat(i int) {
	if i < 0 || i >= len(m.chats) {
		return
	}
	id := m.chats[i].ID
	if id != m.current {
		m.stopHistoryRefresh()
		m.cancelPreviews()
		m.previews = make(map[string]preview)
		m.previewOrder = nil
		m.stopVideo()
		m.clearImage()
		m.messageID = ""
		m.current = id
		m.messages = m.backend.Messages(id)
		m.selectedMessage = max(0, len(m.messages)-1)
		m.timelineStart = 0
		m.timelineScrolled, m.timelineFollowTail = false, false
	}
	m.selected = i
	m.sidebarScrolled = false
}
func (m *Model) moveMessage(delta int) {
	m.timelineScrolled, m.timelineFollowTail = false, false
	m.clearImage()
	m.selectedMessage = max(0, min(len(m.messages)-1, m.selectedMessage+delta))
	if len(m.messages) > 0 {
		m.messageID = m.messages[m.selectedMessage].ID
	} else {
		m.messageID = ""
	}
}
func (m *Model) loadImage() tea.Cmd {
	if len(m.messages) == 0 || !m.messages[m.selectedMessage].Image {
		return nil
	}
	m.clearImage()
	m.imageOpen = true
	m.status = "Loading photo…"
	m.statusError = false
	msg := m.messages[m.selectedMessage]
	m.messageID = msg.ID
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelImage = cancel
	generation := m.imageGeneration
	backend := m.backend
	return func() tea.Msg {
		result, err := backend.Get(ctx, messageRef(msg, false), chat.MediaQuery{Policy: chat.PreferLocal})
		return imageResult{generation, result, mediaOutcome(result, err)}
	}
}
func mediaOutcome(result chat.MediaResult, err error) error {
	if err != nil {
		return err
	}
	if result.HasAsset() {
		return nil
	}
	p := result.State.Problem
	if p.Message == "" {
		p.Message = "Media is unavailable on this device"
	}
	return p
}

// Update applies local input and schedules explicitly requested backend actions.
func (m *Model) update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case previewResult:
		m.acceptPreview(msg)
		return m, nil
	case avatarResult:
		m.acceptAvatar(msg)
		return m, nil
	case videoResult:
		if msg.generation != m.videoGeneration {
			return m, nil
		}
		if m.cancelVideo != nil {
			m.cancelVideo()
			m.cancelVideo = nil
		}
		m.videoMessage = ""
		m.statusError = msg.err != nil
		if msg.err != nil {
			m.status = chat.Safe(msg.err.Error())
		} else {
			m.status = "Video playback finished"
		}
		return m, nil
	case historyResult:
		m.acceptHistory(msg)
		return m, nil
	case retryResult:
		m.acceptRetry(msg)
		return m, nil
	case tea.MouseClickMsg:
		return m, m.mouseClick(msg)
	case tea.MouseWheelMsg:
		m.mouseWheel(msg)
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = max(1, msg.Width), max(1, msg.Height)
		m.pictureGeometry = ""
		if m.output != nil {
			m.output.invalidate()
		}
		return m, nil
	case tickMsg:
		if m.quitting {
			return m, nil
		}
		m.refresh()
		retry := m.retryConnection()
		history := m.refreshHistory(false)
		m.appearanceTicks++
		if m.appearanceTicks >= 20 {
			m.appearanceTicks = 0
			return m, tea.Batch(tick(), retry, history, m.appearanceRefresh())
		}
		return m, tea.Batch(tick(), retry, history)
	case appearanceResult:
		if msg.generation != m.appearanceGeneration || m.picker != nil || m.options.Theme != "" {
			return m, nil
		}
		if msg.err != nil {
			m.status, m.statusError = "appearance: "+msg.err.Error(), true
			return m, nil
		}
		if msg.choice.Name != m.palette.Name {
			m.applyPalette(msg.choice.Theme)
		}
		m.appearanceScope = msg.choice.Scope
		return m, nil
	case connectResult:
		m.statusError = msg.err != nil
		if m.cancelConnection != nil {
			m.cancelConnection()
			m.cancelConnection = nil
		}
		m.refresh()
		if msg.err != nil {
			m.status = "Connection stopped · c to retry; inspect profile permissions if needed"
		}
		return m, nil
	case sendResult:
		m.sending = false
		m.statusError = msg.err != nil
		if msg.err != nil {
			m.status = chat.Safe(msg.err.Error())
		} else {
			m.status = ""
		}
		m.refresh()
		return m, nil
	case imageResult:
		if msg.generation != m.imageGeneration {
			return m, nil
		}
		m.statusError = msg.err != nil
		if m.cancelImage != nil {
			m.cancelImage()
			m.cancelImage = nil
		}
		if msg.err != nil {
			m.status = chat.Safe(msg.err.Error())
			m.imageOpen = false
		} else {
			key := mediaKey(m.messages[m.selectedMessage])
			p, ok := m.previews[key]
			if !ok || !p.full || p.png != msg.result.Asset.Data {
				p = assetPreview(key, msg.result.Asset)
			}
			m.picture, m.picturePNG, m.pictureID = p.img, p.png, p.id
			m.pictureWidth, m.pictureHeight = p.width, p.height
			m.pictureFrame = p.frame
			m.status = "Image · click / Esc back · f fullscreen"
		}
		return m, nil
	case tea.PasteMsg:
		if m.overlay == "" && m.focus == focusCompose {
			m.insert(msg.Content)
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.keyPress(msg)
	}
	return m, nil
}

func (m *Model) keyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" || key == "ctrl+q" {
		m.quitting = true
		m.stopRetry()
		m.stopHistoryRefresh()
		if m.cancelConnection != nil {
			m.cancelConnection()
		}
		m.clearImage()
		m.cancelPreviews()
		m.cancelAvatars()
		m.stopVideo()
		return m, tea.Quit
	}
	if m.picker != nil {
		m.pickerKey(key)
		return m, nil
	}
	if key == "ctrl+t" {
		m.openPicker()
		return m, nil
	}
	if m.overlay != "" {
		return m.overlayKey(key)
	}
	if m.imageOpen {
		switch key {
		case keyEscape:
			m.clearImage()
			m.status = ""
		case "f":
			m.fullscreen = !m.fullscreen
			m.pictureGeometry = ""
		}
		return m, nil
	}
	if m.focus == focusSearch {
		switch key {
		case keyEscape:
			m.filter = ""
			m.focus = focusChats
		case keyEnter:
			m.focus = focusChats
		case "backspace":
			r := []rune(m.filter)
			if len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		default:
			if msg.Text != "" && len([]rune(m.filter)) < 100 {
				m.filter += chat.Safe(msg.Text)
			}
		}
		m.sidebarScrolled = false
		m.refresh()
		return m, nil
	}
	if m.focus == focusCompose {
		return m.composeKey(key, msg.Text)
	}
	return m.navigationKey(key)
}

func (m *Model) overlayKey(key string) (tea.Model, tea.Cmd) {
	if key == keyEscape {
		if m.overlay == overlayPairing && m.cancelConnection != nil {
			m.cancelConnection()
		}
		m.overlay = ""
		return m, nil
	}
	if m.overlay == overlayConnect && key == keyEnter {
		if m.width < 76 || m.height < 18 {
			return m, nil
		}
		m.overlay = overlayPairing
		m.status = ""
		ctx, cancel := context.WithCancel(m.ctx)
		m.cancelConnection = cancel
		backend := m.backend
		return m, func() tea.Msg { return connectResult{backend.Connect(ctx)} }
	}
	return m, nil
}

func (m *Model) composeKey(key, text string) (tea.Model, tea.Cmd) {
	switch key {
	case keyEscape:
		m.focus = focusTimeline
	case keyTab:
		m.focus = focusChats
	case keyEnter:
		d := m.drafts[m.current]
		message := string(d.text)
		if m.sending || !m.state.Connected || m.current == "" || strings.TrimSpace(message) == "" {
			return m, nil
		}
		m.sending = true
		m.drafts[m.current] = editor{}
		m.status = "Sending once…"
		id, backend, ctx := m.current, m.backend, m.ctx
		return m, func() tea.Msg { return sendResult{backend.Send(ctx, id, message)} }
	case "alt+enter", "shift+enter":
		m.insert("\n")
	default:
		m.edit(key, text)
	}
	return m, nil
}

func (m *Model) navigationKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "?", "h":
		m.overlay = "help"
	case "r":
		return m, m.refreshHistory(true)
	case "c":
		if !m.state.Busy && !m.state.Connected {
			m.pauseReconnect()
			m.overlay = overlayConnect
		}
	case "/":
		m.focus = focusSearch
	case keyTab:
		if m.focus == focusChats {
			m.focus = focusTimeline
			m.backend.Read(m.current)
		} else {
			m.focus = focusChats
		}
	case "shift+tab":
		if m.focus == focusChats {
			m.focus = focusTimeline
			m.backend.Read(m.current)
		} else {
			m.focus = focusChats
		}
	case keyEscape:
		if m.cancelVideo != nil {
			m.stopVideo()
			m.status = "Video playback cancelled"
			return m, nil
		}
		if !m.state.Connected {
			m.pauseReconnect()
			m.status, m.statusError = "Automatic reconnect paused · c to retry", false
		}
		m.focus = focusChats
	case "j", "down":
		if m.focus == focusChats {
			m.selectChat(min(len(m.chats)-1, m.selected+1))
		} else {
			m.moveMessage(1)
		}
	case "k", "up":
		if m.focus == focusChats {
			m.selectChat(max(0, m.selected-1))
		} else {
			m.moveMessage(-1)
		}
	case "pgup":
		if m.focus == focusChats {
			m.selectChat(max(0, m.selected-8))
		} else {
			m.moveMessage(-8)
		}
	case "pgdown":
		if m.focus == focusChats {
			m.selectChat(min(len(m.chats)-1, m.selected+8))
		} else {
			m.moveMessage(8)
		}
	case "home":
		if m.focus == focusTimeline {
			m.moveMessage(-len(m.messages))
		}
	case "end":
		if m.focus == focusTimeline {
			m.moveMessage(len(m.messages))
			m.messageID = ""
			m.timelineStart = 0
		}
	case "v":
		// One view key: the selected video plays (or cancels), photos open.
		if len(m.messages) > 0 && m.messages[m.selectedMessage].Video {
			return m, m.playVideo()
		}
		return m, m.loadImage()
	case "i", "f":
		return m, m.loadImage()
	case keyEnter:
		m.focus = focusCompose
	}
	return m, nil
}
func (m *Model) insert(text string) {
	d := m.drafts[m.current]
	r := []rune(chat.Safe(text))
	r = r[:min(len(r), 8000-len(d.text))]
	next := append([]rune(nil), d.text[:d.cursor]...)
	next = append(next, r...)
	next = append(next, d.text[d.cursor:]...)
	d.text = next
	d.cursor += len(r)
	m.drafts[m.current] = d
}
func (m *Model) edit(key, text string) {
	d := m.drafts[m.current]
	switch key {
	case "left":
		d.cursor = max(0, d.cursor-1)
	case "right":
		d.cursor = min(len(d.text), d.cursor+1)
	case "home":
		d.cursor = 0
	case "end":
		d.cursor = len(d.text)
	case "backspace":
		if d.cursor > 0 {
			d.text = append(d.text[:d.cursor-1], d.text[d.cursor:]...)
			d.cursor--
		}
	case "delete":
		if d.cursor < len(d.text) {
			d.text = append(d.text[:d.cursor], d.text[d.cursor+1:]...)
		}
	default:
		m.insert(text)
		return
	}
	m.drafts[m.current] = d
}
func qrLines(bitmap [][]bool) []string {
	rows := make([]string, 0, (len(bitmap)+1)/2)
	for y := 0; y < len(bitmap); y += 2 {
		var b strings.Builder
		b.WriteString("\x1b[30;47m")
		for x := range bitmap[y] {
			top := bitmap[y][x]
			bottom := false
			if y+1 < len(bitmap) {
				bottom = bitmap[y+1][x]
			}
			switch {
			case top && bottom:
				b.WriteRune('█')
			case top:
				b.WriteRune('▀')
			case bottom:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteString("\x1b[0m")
		rows = append(rows, b.String())
	}
	return rows
}
