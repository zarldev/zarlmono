package ui

import (
	"fmt"
	"net/url"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

// inputTail uses the screen's width policy and retains whole graphemes, not
// partial wide cells. The returned width leaves the cursor in its own cell.
func inputTail(text string, width int, method uv.WidthMethod) (string, int) {
	positions := make([]int, 0, len(text))
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		start, _ := g.Positions()
		positions = append(positions, start)
	}
	start, cells := len(text), 0
	for i := len(positions) - 1; i >= 0; i-- {
		w := method.StringWidth(text[positions[i]:start])
		if cells+w > width {
			break
		}
		cells += w
		start = positions[i]
	}
	return text[start:], cells
}

// interactionDocument is a snapshot of renderable text; building it has no side effects.
type interactionDocument struct {
	title    string
	body     []string
	hint     string
	picker   bool
	headings map[int]bool // wrapped body rows that begin a Help section
	disabled map[int]bool // unavailable menu entries remain readable/selectable
}

func interactionLines(text string, width int) []string {
	if width < 1 {
		return nil
	}
	// Sanitize before wrapping so terminal controls cannot create rows or styling.
	return strings.Split(ansi.Wrap(tableText(text), width, ""), "\n")
}

func buildInteractionDocument(m *model, width int) interactionDocument {
	d := interactionDocument{hint: hintEscCancel}
	add := func(s string) { d.body = append(d.body, interactionLines(s, width)...) }
	switch m.overlay {
	case overlayMenu:
		d.title, d.picker = "settings / actions", true
		d.disabled = make(map[int]bool)
		entries := m.menuEntries()
		d.title = fmt.Sprintf("settings / actions · %d/%d", min(len(entries), max(1, m.menu.index+1)), len(entries))
		for i, entry := range entries {
			label := entry.label
			if entry.disabled != "" {
				label += " (unavailable)"
				d.disabled[i] = true
			}
			d.body = append(d.body, "  "+label)
		}
		d.hint = "Enter select · Esc back"
		if m.menu.index >= 0 && m.menu.index < len(entries) && entries[m.menu.index].disabled != "" {
			d.hint = "Esc back · " + entries[m.menu.index].disabled
		}
	case overlayLyricsConsent:
		d.title = "lyrics source"
		add("When Spotify has no lyrics, LRCLIB receives the track title, artist, album and duration; never Spotify credentials. Lyrics are cached locally.")
		c := m.lyrics.consent
		switch {
		case !c.known:
			add("checking saved preference…")
			d.hint = "Esc close"
		case c.err != nil:
			add("Saved preference could not be checked.")
			d.hint = "Esc close"
		case c.allowed:
			add("LRCLIB fallback enabled")
			d.hint = "Enter toggle · Esc close"
		default:
			add("LRCLIB fallback disabled")
			d.hint = "Enter toggle · Esc close"
		}
	case searchName:
		d.title = "saved search (Enter to query cache)"
		if m.searchHome {
			d.title = "search saved library (Enter to filter)"
		}
		d.body = []string{"> " + tableText(m.input) + "▏"}
		d.hint = "Enter search · Esc cancel"
	case overlayCatalogSearch:
		d.title = "search Spotify catalog"
		d.body = []string{"> " + tableText(m.input) + "▏"}
		d.hint = "Enter search · Esc cancel"
	case openKind:
		d.title = "open spotify uri"
		d.body = []string{"> " + tableText(m.input) + "▏"}
		d.hint = "Enter open · Esc cancel"
	case overlayPass:
		d.title = "connect · vault passphrase"
		if m.phase == 1 {
			d.title = "connect · confirm passphrase"
		}
		d.body = []string{"> " + strings.Repeat("•", len([]rune(m.input))) + "▏"}
		d.hint = "Enter continue · Esc cancel"
	case overlayAuth:
		d.title = "connect · authorization"
		add(m.auth.URL)
		add(m.auth.Code)
		d.hint = hintEscCancel
	case overlayHelp:
		d.title = overlayHelp
		d.headings = make(map[int]bool)
		for _, section := range shortcutReference() {
			d.headings[len(d.body)] = true
			add(section.title)
			for _, entry := range section.lines {
				add(entry)
			}
		}
		d.hint = "Enter/Esc close"
	case overlayError:
		d.title = m.detailTitle
		if d.title == "" {
			d.title = "saved collection error"
		}
		add(strings.TrimSpace(m.detailError))
		d.hint = "Enter/Esc close"
	case overlayArtistPicker:
		d.title = "choose artist"
		d.picker = true
		for _, a := range m.artistChoices {
			d.body = append(d.body, "  "+tableText(a.Name))
		}
		d.hint = "Enter open · Esc cancel"
	case overlayLibraryAuthConfirm:
		d.title = "spotify library authorization"
		add("read-only scopes: user-library-read, user-follow-read")
		add("Enter to authorize saved collections; no browser opens automatically")
		if m.status != "" {
			add(m.status)
		}
		d.hint = "Enter to authorize · Esc cancel"
	case overlayLibraryAuthWait:
		d.title = "spotify library authorization"
		add("read-only scopes: user-library-read, user-follow-read")
		add("copy URL into browser manually; waiting for callback…")
		if m.libraryAuthURL == "" {
			add("preparing authorization URL…")
		} else {
			add(m.libraryAuthURL)
			if parsed, err := url.Parse(m.libraryAuthURL); err == nil {
				if callback := parsed.Query().Get("redirect_uri"); callback != "" {
					add("callback: " + callback)
				}
			}
		}
		d.hint = hintEscCancel
	}
	return d
}

func (m *model) interactionVisible() bool {
	switch m.overlay {
	case overlayMenu, searchName, overlayCatalogSearch, openKind, overlayPass, overlayAuth, overlayHelp, overlayError, overlayArtistPicker, overlayLibraryAuthConfirm, overlayLibraryAuthWait, overlayLyricsConsent:
		return true
	}
	return false
}

// Geometry depends on dimensions and document length only, never listBottom or preview.
func (m *model) interactionRows() int {
	if !m.interactionVisible() || m.height < 4 || m.width < 1 {
		return 0
	}
	maxRows := max(0, m.height-5)
	if maxRows < 3 {
		maxRows = max(0, m.height-2) // Tiny screens may use header rows, never the status/footer.
	}
	if maxRows == 0 {
		return 0
	}
	rows := min(previewRows, maxRows)
	switch m.overlay {
	case overlayAuth, overlayLibraryAuthWait:
		d := buildInteractionDocument(m, max(0, m.width-2))
		rows = min(maxRows, max(rows, len(d.body)+2))
	}
	return rows
}
func (m *model) interactionTop() int { return max(0, m.height-2-m.interactionRows()) }

func (m *model) resetInteractionScroll() {
	m.interactionScroll = 0
	m.interactionKind = m.overlay
}
func (m *model) scrollInteraction(delta int) {
	if !m.interactionVisible() {
		return
	}
	if m.interactionKind != m.overlay {
		m.resetInteractionScroll()
	}
	d := buildInteractionDocument(m, max(0, m.width-2))
	visible := max(0, m.interactionRows()-2)
	m.interactionScroll = max(0, min(max(0, len(d.body)-visible), m.interactionScroll+delta))
}

func (m *model) drawInteraction(b uv.Screen) {
	rows := m.interactionRows()
	if rows == 0 {
		return
	}
	top, width := m.interactionTop(), m.width
	d := buildInteractionDocument(m, max(0, width-2))
	// The panel replaces complete screen cells, including stale wide glyphs and styles.
	for y := top - 1; y < top+rows; y++ {
		if y < 0 || y >= m.height-2 {
			continue
		}
		m.line(b, 0, y, width, strings.Repeat(" ", width), m.palette.Fg)
	}
	if top > 0 {
		m.chromeLine(b, 0, top-1, width, m.chrome().Rule("", width, false))
	}
	if width < 2 {
		return
	}
	inner := width - 2
	titleColour := m.palette.Primary
	if m.overlay == overlayError {
		titleColour = m.palette.Error
		if strings.Contains(m.detailTitle, "refresh") || httpFailureCode(m.detailError) == "429" {
			titleColour = m.palette.Warning
		}
	}
	if m.overlay == overlayError {
		m.boldLine(b, 1, top, inner, tableText(d.title), titleColour)
	} else {
		m.chromeLine(b, 1, top, inner, m.chrome().PaneTitle(tableText(d.title), inner, true))
	}
	visible := max(0, rows-2)
	start := 0
	if m.interactionKind == m.overlay {
		start = max(0, m.interactionScroll)
	}
	start = min(start, max(0, len(d.body)-visible))
	pickerIndex := m.artistChoiceIndex
	if m.overlay == overlayMenu {
		pickerIndex = m.menu.index
	}
	if d.picker && visible > 0 && len(d.body) > 0 {
		chosen := max(0, min(pickerIndex, len(d.body)-1))
		if chosen < start || chosen >= start+visible {
			start = ViewportStart(len(d.body), chosen, visible)
		}
	}
	for i := 0; i < visible && start+i < len(d.body); i++ {
		index := start + i
		text := d.body[index]
		switch {
		case d.headings[index]:
			m.chromeLine(b, 1, top+1+i, inner, m.chrome().PaneLabel(text, false))
		case d.picker && index == pickerIndex:
			m.selectionLine(b, 1, top+1+i, inner, m.chrome().Marker(true, false)+strings.TrimPrefix(text, "  "))
		case d.disabled[index]:
			m.line(b, 1, top+1+i, inner, text, m.palette.Subtle)
		case m.overlay == overlayPass || m.overlay == openKind || m.overlay == searchName || m.overlay == overlayCatalogSearch:
			// Truncate from the left to keep the cursor and newest input visible.
			text = strings.TrimSuffix(text, "▏")
			method := b.WidthMethod()
			valueWidth := max(0, inner-1)
			text, cells := inputTail(text, valueWidth, method)
			uv.NewStyledString(m.palette.Fg.FG()+text+"\x1b[0m").Draw(b, uv.Rect(1, top+1+i, valueWidth, 1))
			cursorX := 1 + cells
			m.line(b, cursorX, top+1+i, 1, "▏", m.palette.Primary)
		default:
			m.line(b, 1, top+1+i, inner, text, m.palette.Fg)
		}
	}
	hint := d.hint
	if len(d.body) > visible {
		hint += " · PgUp/PgDown scroll"
	}
	m.line(b, 1, top+rows-1, inner, hint, m.palette.Subtle)
}
