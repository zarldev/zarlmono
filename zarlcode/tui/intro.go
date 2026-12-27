package tui

import (
	_ "embed"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/prefs"

	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

// introLogoLarge is the full ZARLCODE banner; introLogoSmall is the compact
// wordmark shown when the terminal is too narrow for the banner.
//
//go:embed logo.txt
var introLogoLarge string

// logoWidth is the display width of the widest line in a multi-line logo.

type introFocus int

const (
	introFocusPrompt introFocus = iota
	introFocusSessions
)

type introPane struct {
	wsRoot         string
	sessions       []sessionSummary
	cursor         int
	focus          introFocus
	searching      bool
	searchQuery    []rune
	matches        []int
	documents      []searchDocument // normalized search text, in sessions order
	renameID       string
	renameObserved db.SessionLabel
	renameInput    composer
	blockedID      string // session whose workspace guidance was requested
	prompt         []rune
	pos            int
	err            string
	provider       string
	model          string
	setupRequired  bool
	setupBlocked   bool
	setupError     string
}

func newIntroPane(wsRoot string, sessions []sessionSummary, provider, model string) *introPane {
	p := &introPane{
		wsRoot:   wsRoot,
		sessions: sessions,
		focus:    introFocusPrompt,
		provider: provider,
		model:    model,
	}
	p.sortSessions()
	return p
}

func (p *introPane) handleKey(m *UI, msg tea.KeyPressMsg) tea.Cmd {
	if p.setupRequired && p.setupBlocked {
		if msg.String() == "enter" && p.renameID == "" {
			p.err = "configure a usable provider before starting; v inspects saved history"
			return nil
		}
		// Saved history remains inspectable without provider credentials.
		if p.focus != introFocusSessions && msg.String() != "tab" && msg.String() != "shift+tab" {
			return nil
		}
	}

	switch msg.String() {
	case "tab", "shift+tab":
		if len(p.sessions) > 0 {
			if p.focus == introFocusPrompt {
				p.focus = introFocusSessions
			} else {
				p.focusPrompt()
			}
		}
		return nil
	}

	if p.searching {
		return p.handleSearchKey(m, msg)
	}
	if p.renameID != "" {
		return p.handleRenameKey(m, msg)
	}
	if msg.String() == "ctrl+n" {
		if session, ok := p.selectedLocalSession(); ok {
			p.focus = introFocusSessions
			p.renameID = session.ID
			p.renameObserved = db.SessionLabel{Text: session.Label, Manual: session.LabelManual}
			p.renameInput.setText(session.Label)
			p.err = ""
		}
		return nil
	}
	if p.focus == introFocusPrompt {
		return p.handlePromptKey(m, msg)
	}
	return p.handleSessionKey(m, msg)
}

func (p *introPane) handlePaste(content string) {
	switch {
	case p.renameID != "":
		p.insertName(content)
	case p.searching:
		p.insertSearch(content)
	case p.focus == introFocusPrompt:
		p.insert(content)
	}
}

func (p *introPane) handlePromptKey(m *UI, msg tea.KeyPressMsg) tea.Cmd {
	if isMultilineInsertKey(msg) {
		p.insert("\n")
		return nil
	}
	switch msg.String() {
	case "enter":
		if p.setupRequired {
			if m.settings == nil || m.settings.Svc == nil {
				p.err = "settings are unavailable"
				return nil
			}
			selection := prefs.ModelSelection{Provider: p.provider, Model: p.model}
			if err := m.settings.Svc.SetModelSelection(m.appContext(), prefs.ScopeGlobal, selection); err != nil {
				p.err = "save defaults: " + err.Error()
				return nil
			}
			p.setupRequired = false
			p.setupError = ""
			return m.dismissIntroFresh("")
		}
		return m.dismissIntroFresh(strings.TrimSpace(string(p.prompt)))
	case "esc":
		p.err = ""
		p.blockedID = ""
	case "backspace", "shift+backspace":
		p.backspace()
	case "delete", "shift+delete":
		if p.pos < len(p.prompt) {
			p.prompt = append(p.prompt[:p.pos], p.prompt[p.pos+1:]...)
		}
	case "left":
		if p.pos > 0 {
			p.pos--
		}
	case "right":
		if p.pos < len(p.prompt) {
			p.pos++
		}
	case "home":
		p.pos = 0
	case "end":
		p.pos = len(p.prompt)
	default:
		if msg.Text != "" {
			p.insert(msg.Text)
		}
	}
	return nil
}

func isMultilineInsertKey(msg tea.KeyPressMsg) bool {
	k := msg.Key()
	if k.Code == tea.KeyEnter || k.Code == tea.KeyReturn || k.Code == tea.KeyKpEnter {
		return k.Mod&tea.ModShift != 0 || k.Mod&tea.ModAlt != 0 || k.Mod&tea.ModCtrl != 0
	}
	return msg.String() == "ctrl+j"
}

func (p *introPane) handleSessionKey(m *UI, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "/":
		p.searching = true
		p.searchQuery = nil
		p.refreshMatches("")
	case "p":
		return p.toggleSelectedSessionPin(m)
	case "v":
		if session, ok := p.selectedLocalSession(); ok {
			if err := m.OpenSavedSessionInspection(m.appContext(), session.ID); err != nil {
				p.err = err.Error()
			}
		}
	case "enter":
		return p.openSelection(m)
	case "esc":
		p.err = ""
		p.focusPrompt()
	case "up", "k":
		p.selectMatch(p.cursor - 1)
	case "down", "j":
		p.selectMatch(p.cursor + 1)
	case "home", "g":
		p.selectMatch(0)
	case "end", "G":
		p.selectMatch(len(p.matches) - 1)
	case "pgup", "ctrl+u":
		p.selectMatch(p.cursor - introVisibleSessions)
	case "d", "delete":
		if session, ok := p.selectedLocalSession(); ok {
			m.openIntroDeleteConfirmation(session.ID)
		}
	case "pgdown", "ctrl+d":
		p.selectMatch(p.cursor + introVisibleSessions)
	}
	return nil
}

func (p *introPane) toggleSelectedSessionPin(m *UI) tea.Cmd {
	session, ok := p.selectedLocalSession()
	if !ok {
		return nil
	}
	p.err = ""
	return m.setIntroSessionPinned(session.ID, db.SessionPin{Pinned: session.Pinned, At: session.PinnedAt})
}

func (p *introPane) endRename() {
	p.renameID = ""
	p.renameObserved = db.SessionLabel{}
	p.renameInput = composer{}
}

// Leaving the picker discards only its transient editors, never the prompt.
func (p *introPane) focusPrompt() {
	if p.searching {
		p.endSearch()
	}
	p.endRename()
	p.blockedID = ""
	p.focus = introFocusPrompt
}

func (p *introPane) insertName(text string) {
	remaining := maxSessionLabelRunes - len(p.renameInput.value)
	if remaining > 0 {
		runes := []rune(strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(text))
		p.renameInput.insert(string(runes[:min(len(runes), remaining)]))
	}
}

func (p *introPane) handleRenameKey(m *UI, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+n":
		p.endRename()
	case "enter":
		id, observed, name := p.renameID, p.renameObserved, p.renameInput.text()
		p.endRename()
		return m.renameIntroSession(id, observed, name)
	case "backspace":
		p.renameInput.backspace()
	case "delete":
		p.renameInput.deleteForward()
	case "left":
		p.renameInput.left()
	case "right":
		p.renameInput.right()
	case "home":
		p.renameInput.cursor = 0
	case "end":
		p.renameInput.cursor = len(p.renameInput.value)
	default:
		if msg.Text != "" {
			p.insertName(msg.Text)
		}
	}
	return nil
}

func (p *introPane) endSearch() {
	p.searching = false
	p.searchQuery = nil
	p.refreshMatches("")
}

func (p *introPane) handleSearchKey(m *UI, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		p.endSearch()
	case "enter":
		return p.openSelection(m)
	case "up":
		p.selectMatch(p.cursor - 1)
	case "down":
		p.selectMatch(p.cursor + 1)
	case "backspace":
		if len(p.searchQuery) > 0 {
			p.searchQuery = p.searchQuery[:len(p.searchQuery)-1]
			p.refreshMatches(string(p.searchQuery))
		}
	default:
		if msg.Text != "" {
			p.insertSearch(msg.Text)
		}
	}
	return nil
}

func (p *introPane) insert(s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	rs := []rune(s)
	out := make([]rune, 0, len(p.prompt)+len(rs))
	out = append(out, p.prompt[:p.pos]...)
	out = append(out, rs...)
	out = append(out, p.prompt[p.pos:]...)
	p.prompt = out
	p.pos += len(rs)
}

func (p *introPane) backspace() {
	if p.pos == 0 {
		return
	}
	p.prompt = append(p.prompt[:p.pos-1], p.prompt[p.pos:]...)
	p.pos--
}

const introVisibleSessions = 7

func (p *introPane) draw(scr uv.Screen, area uv.Rectangle, planMode bool) {
	w, h := area.Dx(), area.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	logoCol := palette.Primary
	if planMode {
		logoCol = palette.PlanMode
	}

	// --- info block: lines share a common left edge, block centered ---
	var infoBlock []string
	if p.setupRequired {
		if p.setupBlocked {
			infoBlock = append(infoBlock,
				palette.Primary.On("setup required"),
				palette.Muted.On("Choose a provider and model, then add credentials if that provider needs them."),
				palette.Muted.On("Press ctrl+s to configure. Zarlcode will not make a model request during setup."),
			)
		} else {
			infoBlock = append(infoBlock,
				palette.Primary.On("first-run setup"),
				palette.Muted.On("Zarlcode is ready to use the selected provider with default settings."),
				palette.Muted.On("Press enter to accept defaults, or ctrl+s to configure. No model request will be made during setup."),
			)
		}
		if p.setupError != "" {
			infoBlock = append(infoBlock, palette.Subtle.On(p.setupError))
		}
		infoBlock = append(infoBlock, "")
	}
	if p.err != "" {
		infoBlock = append(infoBlock, palette.Error.On("session: "+p.err), "")
	}
	if hint := p.workspaceHint(); hint != "" {
		infoBlock = append(infoBlock, palette.Muted.On(hint), "")
	}
	infoBlock = append(infoBlock, p.promptLines(w, planMode)...)
	if m := p.modelLine(); m != "" {
		infoBlock = append(infoBlock, m)
	}
	if m := p.activeLine(); m != "" {
		infoBlock = append(infoBlock, m)
	}
	infoBlock = append(infoBlock, "")
	infoBlock = append(infoBlock, p.sessionLines(w)...)
	infoBlock = append(infoBlock, "")
	infoBlock = append(infoBlock, p.footer())
	drawSplash(scr, area, logoCol, infoBlock)
}

func (p *introPane) activeLine() string {
	return palette.Muted.On("workspace  ") + palette.Subtle.On(shortenHome(p.wsRoot))
}

func (p *introPane) modelLine() string {
	if p.provider == "" && p.model == "" {
		return ""
	}
	label := palette.Muted.On("model     ")
	detail := p.provider
	if p.model != "" {
		if detail != "" {
			detail += " / "
		}
		detail += p.model
	}
	if detail == "" {
		return ""
	}
	return label + palette.Subtle.On(detail)
}

func (p *introPane) promptLines(width int, planMode bool) []string {
	border := palette.Border
	accent := palette.Primary
	placeholder := "What are we building?"
	if planMode {
		border = palette.PlanMode
		accent = palette.PlanMode
		placeholder = "What should we plan?"
	}
	if p.focus == introFocusPrompt {
		border = accent
	}
	return splashPromptBoxLines(width, border, accent, func(textWidth int) []string {
		return p.promptDisplayLines(accent, placeholder, textWidth)
	})
}

const introPromptMaxLines = 6

func (p *introPane) promptDisplayLines(accent theme.Color, placeholder string, width int) []string {
	if len(p.prompt) == 0 {
		return []string{palette.Muted.On(placeholder)}
	}
	// Build logical lines (split on \n) with an unstyled cursor marker
	// inserted at the cursor position. Wrapping happens after — tracking
	// the cursor display line via the unstyled marker and styling later
	// avoids any ANSI-width interference with lipgloss wrapping.
	var logical []string
	var b strings.Builder
	for i, r := range p.prompt {
		if p.focus == introFocusPrompt && i == p.pos {
			b.WriteRune('▏')
		}
		if r == '\n' {
			logical = append(logical, b.String())
			b.Reset()
			continue
		}
		b.WriteRune(r)
	}
	if p.focus == introFocusPrompt && p.pos == len(p.prompt) {
		b.WriteRune('▏')
	}
	logical = append(logical, b.String())

	// Wrap each logical line at the inner box width.
	var display []string
	for _, line := range logical {
		wrapped := wrapText(line, width)
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}
		display = append(display, wrapped...)
	}

	// Find which display line holds the cursor marker.
	cursorDisplay := -1
	if p.focus == introFocusPrompt {
		for i, line := range display {
			if strings.ContainsRune(line, '▏') {
				cursorDisplay = i
				break
			}
		}
	}

	// Style the cursor marker now that wrapping is settled.
	for i := range display {
		display[i] = strings.ReplaceAll(display[i], "▏", accent.On("▏"))
	}

	if len(display) <= introPromptMaxLines {
		return display
	}
	if cursorDisplay < 0 {
		return display[:introPromptMaxLines]
	}
	start := max(cursorDisplay-introPromptMaxLines+1, 0)
	if start+introPromptMaxLines > len(display) {
		start = len(display) - introPromptMaxLines
	}
	return display[start : start+introPromptMaxLines]
}

func padStyled(s string, width int) string {
	if pad := width - ansi.StringWidth(s); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

func (p *introPane) sessionLines(width int) []string {
	head := "sessions · all workspaces"
	if p.renameID != "" {
		head = "rename session"
	} else if p.searching {
		head = "search sessions: " + string(p.searchQuery) + "▏"
	}
	if len(p.sessions) == 0 {
		return []string{palette.Subtle.On(head), palette.Muted.On("  (none yet — type above to start fresh)")}
	}
	if len(p.matches) == 0 {
		return []string{palette.Subtle.On(head), palette.Muted.On("  No matching sessions · esc clear")}
	}
	if len(p.matches) > introVisibleSessions {
		head += fmt.Sprintf(" [ %d/%d ]", p.cursor+1, len(p.matches))
	}
	out := []string{palette.Subtle.On(head)}
	start := 0
	if p.cursor >= introVisibleSessions {
		start = p.cursor - introVisibleSessions + 1
	}
	end := min(start+introVisibleSessions, len(p.matches))
	style := terminalChrome()
	markerWidth := ansi.StringWidth(style.Marker(false, false))
	labelWidth := min(42, max(1, (width-markerWidth)/3))
	metadataWidth := width - markerWidth - labelWidth - 2
	for displayIndex := start; displayIndex < end; displayIndex++ {
		s := p.sessions[p.matches[displayIndex]]
		prefix := ""
		if s.Pinned {
			prefix = "★ "
		}
		row := ansi.Truncate(prefix+introSessionDisplayLabel(s), labelWidth, "…")
		if p.renameID != "" && s.ID == p.renameID {
			row = renameWindow(p.renameInput, prefix, labelWidth)
		}
		if metadata := introSessionMetadata(s, metadataWidth); metadata != "" {
			row = padStyled(row, labelWidth) + "  " + metadata
		}
		out = append(out, listRow(style, row, "", min(width, ansi.StringWidth(row)+markerWidth), displayIndex == p.cursor))
	}
	return out
}

// renameWindow reserves a cell for the caret before clipping either side.
func renameWindow(input composer, prefix string, width int) string {
	if width <= 1 {
		return "▏"
	}
	left := prefix + string(input.value[:input.cursor])
	if cells := ansi.StringWidth(left); cells >= width {
		left = "…" + ansi.Cut(left, cells-(width-2), cells)
	}
	right := ansi.Truncate(string(input.value[input.cursor:]), width-1-ansi.StringWidth(left), "")
	return left + "▏" + right
}

func introSessionMetadata(session sessionSummary, width int) string {
	if width <= 0 {
		return ""
	}
	const sep = " · "
	prefix := ""
	if session.HasDraft {
		prefix = "Draft" + sep
		if width <= ansi.StringWidth(prefix) {
			return ansi.Truncate("Draft", width, "")
		}
	}
	available := width - ansi.StringWidth(prefix)
	parts := make([]string, 0, 6)
	if !session.SavedAt.IsZero() {
		parts = append(parts, formatAgo(time.Since(session.SavedAt)))
	} else {
		parts = append(parts, "saved")
	}
	parts = append(parts, fmt.Sprintf("%d msgs", session.Messages))
	// Reserve space for recency and message count, but let the workspace use
	// at least two thirds of the available space. Extra fields yield to it.
	detailsWidth := ansi.StringWidth(sep + strings.Join(parts, sep))
	pathWidth := available - min(detailsWidth, available/3)
	if session.AgentName != "" {
		parts = append(parts, session.AgentName)
	}
	if session.Model != "" {
		parts = append(parts, session.Model)
	}
	if session.PlanTotalCount > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d plan", session.PlanCompletedCount, session.PlanTotalCount))
	}
	if session.ChangedFileCount > 0 {
		parts = append(parts, fmt.Sprintf("%d files", session.ChangedFileCount))
	}

	workspace := "unknown workspace"
	if session.Workspace != "" {
		workspace = strconv.QuoteToGraphic(shortenHome(session.Workspace))
		if cells := ansi.StringWidth(workspace); cells > pathWidth {
			if pathWidth < 4 {
				workspace = "…"
			} else {
				workspace = ansi.TruncateLeft(workspace, cells-pathWidth+2, `"…`)
			}
		}
	} else {
		workspace = ansi.Truncate(workspace, available, "…")
	}
	remaining := available - ansi.StringWidth(workspace)
	var metadata strings.Builder
	metadata.WriteString(prefix)
	metadata.WriteString(workspace)
	for _, part := range parts {
		if cells := ansi.StringWidth(sep) + ansi.StringWidth(part); cells <= remaining {
			metadata.WriteString(sep)
			metadata.WriteString(part)
			remaining -= cells
		}
	}
	return metadata.String()
}

func (p *introPane) selectedSession() (sessionSummary, bool) {
	if p.cursor < 0 || p.cursor >= len(p.matches) {
		return sessionSummary{}, false
	}
	index := p.matches[p.cursor]
	if index < 0 || index >= len(p.sessions) {
		return sessionSummary{}, false
	}
	return p.sessions[index], true
}

func (p *introPane) ownsSession(session sessionSummary) bool {
	return session.Workspace != "" && session.Workspace == p.wsRoot
}

func (p *introPane) openSelection(m *UI) tea.Cmd {
	session, ok := p.selectedSession()
	if !ok {
		return nil
	}
	if session.Workspace == "" {
		p.blockedID = session.ID
		return nil
	}
	if p.ownsSession(session) {
		return m.resumeIntroSession(session.ID)
	}
	return m.copyIntroSession(session)
}

// Management actions must never operate on another workspace's session.
func (p *introPane) selectedLocalSession() (sessionSummary, bool) {
	session, ok := p.selectedSession()
	if !ok {
		return sessionSummary{}, false
	}
	if p.ownsSession(session) {
		return session, true
	}
	p.blockedID = session.ID
	return sessionSummary{}, false
}

func (p *introPane) workspaceHint() string {
	session, ok := p.selectedSession()
	if !ok || p.blockedID == "" || p.blockedID != session.ID {
		return ""
	}
	if session.Workspace == "" {
		return "The original workspace for this session is unknown."
	}
	return "Open zarlcode from " + strconv.QuoteToGraphic(session.Workspace) + " to manage this session."
}

func (p *introPane) selectMatch(index int) {
	p.cursor = max(0, min(index, len(p.matches)-1))
	session, ok := p.selectedSession()
	if p.renameID != "" && (!ok || session.ID != p.renameID) {
		p.endRename()
	}
	if !ok || session.ID != p.blockedID {
		p.blockedID = ""
	}
}

func (p *introPane) refreshMatches(query string) {
	selected, _ := p.selectedSession()
	p.filterSessions(query, selected.ID, 0)
}

// Rebuild only when rows or their order change, not on every keystroke.
func (p *introPane) rebuildSessionSearch(selectedID string, fallback int) {
	p.documents = make([]searchDocument, len(p.sessions))
	for i, s := range p.sessions {
		p.documents[i] = newSearchDocument(s.ID, s.Label, s.AgentName, s.Model, s.ID, s.Workspace)
	}
	p.filterSessions(string(p.searchQuery), selectedID, fallback)
}

func (p *introPane) filterSessions(query, selectedID string, fallback int) {
	p.matches = searchDocuments(p.documents, query)
	p.selectMatch(preserveSearchSelection(p.documents, p.matches, selectedID, fallback))
}

func (p *introPane) sortSessions() {
	selectedID := ""
	if selected, ok := p.selectedSession(); ok {
		selectedID = selected.ID
	}
	sort.SliceStable(p.sessions, func(i, j int) bool {
		left, right := p.sessions[i], p.sessions[j]
		if left.Pinned != right.Pinned {
			return left.Pinned
		}
		if left.Pinned && !left.PinnedAt.Equal(right.PinnedAt) {
			return left.PinnedAt.After(right.PinnedAt)
		}
		return left.SavedAt.After(right.SavedAt)
	})
	p.rebuildSessionSearch(selectedID, 0)
}

func (p *introPane) insertSearch(text string) {
	text = strings.ReplaceAll(text, "\n", " ")
	p.searchQuery = append(p.searchQuery, []rune(text)...)
	p.refreshMatches(string(p.searchQuery))
}

func introSessionDisplayLabel(session sessionSummary) string {
	if label := strings.TrimSpace(session.Label); label != "" {
		return label
	}
	if !session.CreatedAt.IsZero() {
		return session.CreatedAt.Format("2006-01-02 15:04")
	}
	return "Unnamed session"
}

func (p *introPane) footer() string {
	key := func(k string) string { return palette.Subtle.On(k) }
	mut := func(s string) string { return palette.Muted.On(s) }
	if p.focus == introFocusSessions {
		enterBlocked := p.setupRequired && p.setupBlocked
		if p.renameID != "" {
			return key("enter") + mut(" save name    ") + key("esc") + mut(" cancel    ") + key("tab") + mut(" cancel to prompt")
		}
		hint := func(k, action string) string { return key(k) + mut(" "+action) }
		var hints []string
		session, selected := p.selectedSession()
		local := selected && p.ownsSession(session)
		if selected && !local {
			if session.Workspace == "" {
				hints = append(hints, mut("Original workspace unknown"))
			} else if !enterBlocked {
				hints = append(hints, hint("enter", "continue as a copy here"))
			}
		}
		if len(p.matches) > 1 {
			hints = append(hints, hint("↑↓", "pick"))
		}
		if local && !enterBlocked {
			hints = append(hints, hint("enter", "resume"))
		}
		if p.searching {
			hints = append(hints, hint("esc", "end search"), hint("tab", "prompt"))
		} else {
			if local {
				pin := "pin"
				if session.Pinned {
					pin = "unpin"
				}
				hints = append(hints, hint("v", "inspect/recover"), hint("p", pin), hint("ctrl+n", "rename"))
			}
			hints = append(hints, hint("/", "search"), hint("tab", "prompt"))
		}
		return strings.Join(hints, "    ")
	}
	if p.setupRequired {
		if p.setupBlocked {
			return key("ctrl+s") + mut(" configure") + mut("    ") + key("ctrl+c") + mut(" quit")
		}
		return key("enter") + mut(" accept defaults") + mut("    ") + key("ctrl+s") + mut(" configure") + mut("    ") + key("ctrl+c") + mut(" quit")
	}
	return key("enter") + mut(" start") + mut("    ") + key("tab") + mut(" sessions") + mut("    ") + key("ctrl+g") + mut(" keys")
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}
