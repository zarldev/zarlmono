package tui

import (
	"strings"

	lg "charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// --- cached, viewport-bounded render ---

// renderItem serves an item's lines from cache when its (width, version,
// theme) is unchanged. Finished items keep a stable version, so they render
// once per width and are then frozen — until a theme switch bumps themeGen,
// which invalidates the baked-in colours and forces a recolour.
func (tl *timeline) renderItem(it item, width int) []string {
	revision := it.version()
	if e, ok := tl.cache[it]; ok && e.width == width && e.ver == revision && e.gen == themeGen {
		return e.lines
	}
	lines := it.render(width)
	tl.cache[it] = cacheEntry{width: width, ver: revision, gen: themeGen, lines: lines}
	return lines
}

// renderViewport renders only enough items from the bottom to fill
// height lines, then returns the last height lines (auto-follow). Items
// scrolled off the top are never rendered — cost is O(viewport), not
// O(history).
func (tl *timeline) renderViewport(width, height int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	// Cache the geometry so line-based navigation + the scrollbar can
	// clamp/scroll against wrap-accurate totals without re-measuring.
	tl.viewWidth, tl.viewHeight = width, height
	if tl.browsing {
		return tl.renderBrowse(width, height)
	}
	return tl.renderTail(width, height, nil)
}

// renderTail renders the bottom of the timeline (auto-follow), bounded to
// the viewport — the streaming-fast path.
func (tl *timeline) renderTail(width, height int, pending *userItem) []string {
	vis := tl.tailBlocks[:0] // newest-first
	total := 0
	if pending != nil {
		// Render like a user turn, but never put uncommitted input into items,
		// the render cache, navigation or the transcript reducer.
		lines := pending.render(width)
		vis = append(vis, timelineRenderBlock{pendingUserRow, pending, lines})
		total = len(lines)
	}
	for i := len(tl.items) - 1; i >= 0 && total < height; i-- {
		ls := tl.renderItem(tl.items[i], width)
		if len(ls) == 0 {
			// Invisible placeholders (notably a turn's unloaded skills item)
			// occupy no viewport space and must not stop the tail scan early.
			continue
		}
		// In forward render order, a separator belongs immediately before the
		// newer block. vis is newest-first here, so its current last entry is
		// the block that will follow this one.
		if len(vis) > 0 && !itemNested(vis[len(vis)-1].it) {
			total++
		}
		vis = append(vis, timelineRenderBlock{i, tl.items[i], ls})
		total += len(ls)
	}
	var out []string
	vItem, vLocal := tl.visItem[:0], tl.visLocal[:0]
	for j := len(vis) - 1; j >= 0; j-- {
		if len(out) > 0 && !itemNested(vis[j].it) {
			out = append(out, "") // blank only before turn-boundary items
			vItem = append(vItem, -1)
			vLocal = append(vLocal, 0)
		}
		for k, ln := range vis[j].lines {
			out = append(out, ln)
			vItem = append(vItem, vis[j].idx)
			vLocal = append(vLocal, k)
		}
	}
	if len(out) > 0 {
		out = append(out, "")
		vItem = append(vItem, -1)
		vLocal = append(vLocal, 0)
	}
	if len(out) > height {
		cut := len(out) - height
		out, vItem, vLocal = out[cut:], vItem[cut:], vLocal[cut:]
	}
	tl.tailBlocks = vis
	if pending != nil {
		tl.tailBlocks[0] = timelineRenderBlock{} // don't retain the draft in scratch space
	}
	tl.visItem, tl.visLocal = vItem, vLocal
	return out
}

const nestPad = "  "

func turnOwnerPrefixes(label string, style func(string) string) (string, string) {
	return style(label), ""
}

// itemNested reports whether an item is turn activity (rendered tight,
// grouped under a response) rather than a turn-boundary item that gets a
// blank line before it.
func itemNested(it item) bool {
	switch v := it.(type) {
	case *thinkingItem:
		return v.nested
	case *groupItem:
		return v.nested
	case *planItem:
		return v.nested
	case *subAgentItem:
		return v.nested
	case *skillsItem:
		return v.nested
	}
	return false
}

// scrollbarWidth is the column count reserved for the right-edge
// scrollbar gutter — always 1, kept named so future refactors can
// raise it without hunting for the magic number.
const scrollbarWidth = 1

// Like separator rows (-1), provisional rows have no selectable item index.
const pendingUserRow = -2

func (m *UI) pendingUser() *userItem {
	if op := m.liveOperation; op != nil {
		if op.sessionID != m.session.ID || op.cancelled || op.pendingPreview == "" {
			return nil
		}
		return &userItem{text: op.pendingPreview, attachments: transcriptAttachments(m.session.SubmittedAttachments)}
	}
	if m.startupPrompt != "" {
		return &userItem{text: m.startupPrompt, attachments: transcriptAttachments(m.startupAttachmentMetadata)}
	}
	return nil
}

// drawTimeline paints the timeline beneath a persistent status bar. The main
// transcript stays open on the left, right, and bottom so its content reads as
// the primary surface rather than another boxed pane.
func (m *UI) drawTimeline(scr uv.Screen, r uv.Rectangle) {
	if r.Dx() < 5 || r.Dy() < 4 {
		m.drawTimelineTopBar(scr, r)
		return
	}
	g := transcriptGeometry(r)
	// Establish the actual text width before header/scrollbar geometry queries.
	// Otherwise a resize can measure history at both the old and new widths.
	m.timeline.viewWidth, m.timeline.viewHeight = g.content.Dx(), g.content.Dy()
	m.drawTimelineTopBar(scr, r)
	var lines []string
	if pending := m.pendingUser(); pending != nil && !m.timeline.browsing {
		lines = m.timeline.renderTail(g.content.Dx(), g.content.Dy(), pending)
	} else {
		lines = m.timeline.renderViewport(g.content.Dx(), g.content.Dy())
	}
	if m.graphics != nil && !m.overlay.active() {
		m.timelineGraphics = m.timeline.timelineGraphics(g.content, len(lines))
	}
	m.timeline.drawRows(scr, g, lines, m.widthMethod == ansi.GraphemeWidth)
	m.drawTimelineScrollbar(scr, r, g.content.Dy(), len(lines))
}

// transcriptContentWidth uses the pane's available text lane after its gutters.
func transcriptContentWidth(available int) int {
	return max(1, available)
}

func (m *UI) drawTimelineTopBar(scr uv.Screen, r uv.Rectangle) {
	if r.Dx() < 1 || r.Dy() < 1 {
		return
	}
	// Match the transcript inset. Reserve viewport state, then a useful title
	// measure before allowing optional model metadata to consume the row.
	if r.Dx() < 4 {
		drawLine(scr, uv.Rect(r.Min.X, r.Min.Y, r.Dx(), 1), m.sessionDisplayName())
		return
	}
	width := r.Dx() - 3
	left, model, viewport := m.transcriptHeaderSegments()
	// Follow the transcript's non-2027 policy before allocating header cells:
	// joined emoji otherwise occupy more wcwidth cells than grapheme columns.
	if m.widthMethod != ansi.GraphemeWidth {
		left, model = stripWide(left), stripWide(model)
	}
	if width < 24 {
		viewport = ""
		model = ""
	}
	right := viewport
	separator := ""
	if viewport != "" {
		separator = palette.Subtle.On("  ·  ")
	}
	titleReserve := min(ansi.StringWidth(left), max(12, width/2))
	modelWidth := width - titleReserve - 1 - ansi.StringWidth(viewport) - ansi.StringWidth(separator)
	if model != "" && modelWidth >= 8 {
		right = ansi.Truncate(model, modelWidth, "…") + separator + viewport
	}
	style := terminalChrome()
	line := rowLayout(left, right, width)
	drawLine(scr, uv.Rect(r.Min.X+2, r.Min.Y, width, 1), line)
	drawLine(scr, uv.Rect(r.Min.X, r.Min.Y+1, r.Dx(), 1), style.Rule("", r.Dx(), false))
}

func (m *UI) transcriptHeaderSegments() (string, string, string) {
	left := palette.Primary.On("ƶ") + " " + palette.Fg.On(m.sessionDisplayName())
	model := ""
	if name := m.session.Model; name != "" {
		model = palette.Muted.On(name)
	}
	viewport := ""
	if m.timeline.browsing || m.timeline.selectionActive() {
		viewport = palette.Info.On(m.timeline.viewportStateLabel())
	}
	return left, model, viewport
}

func (tl *timeline) viewportStateLabel() string {
	if tl.selectionActive() {
		return "visual"
	}
	_, _, total := tl.layoutIndex(tl.lwidth())
	maxScroll := maxOffset(total, tl.viewHeight)
	if !tl.browsing {
		return "follow 100%"
	}
	percent := 100
	if maxScroll > 0 {
		percent = int(float64(tl.scrollTop) / float64(maxScroll) * 100)
	}
	return "browse " + itoa(percent) + "%"
}

// drawTimelineScrollbar paints a 1-col scrollbar gutter at the right edge
// of the open timeline pane. It stays hidden when there is no scroll range, so
// the gutter does not read as a replacement right border. Track is Border-
// coloured and the thumb is Primary in both follow and browse modes.
func (m *UI) drawTimelineScrollbar(scr uv.Screen, r uv.Rectangle, height int, _ int) {
	if height <= 0 {
		return
	}
	g := m.timeline.scrollbarGeom(height)
	if !g.Active {
		return
	}
	x := r.Max.X - 1 // open transcript: scrollbar owns the final column

	trackGlyph := palette.Border.On("│")
	thumbGlyph := palette.Primary.On("█")
	for i := range height {
		glyph := trackGlyph
		if i >= g.ThumbStart && i <= g.ThumbEnd {
			glyph = thumbGlyph
		}
		drawLine(scr, uv.Rect(x, r.Min.Y+2+i, 1, 1), glyph)
	}
}

// scrollbarGeom describes the live scrollbar geometry derived from the
// timeline's total rendered lines and current viewport position.
type scrollbarGeom struct {
	Active     bool
	Height     int
	ThumbStart int // inclusive, [0, Height)
	ThumbEnd   int // inclusive
}

// scrollbarGeom returns the scrollbar geometry for the given gutter height.
// When browsing we know the total lines and offset from renderBrowse;
// when auto-following (tail mode) the thumb sits at the bottom.
func (tl *timeline) scrollbarGeom(height int) scrollbarGeom {
	if height <= 0 {
		return scrollbarGeom{}
	}
	// The owned layout index is incrementally cached, so follow mode can expose
	// the real bottom-position thumb without flattening or re-rendering history.
	_, _, total := tl.layoutIndex(tl.lwidth())
	offset := tl.scrollTop
	if !tl.browsing {
		offset = maxOffset(total, height)
	}
	return paneScrollbarGeom(total, height, offset)
}

// --- text helpers ---

// wrapText word-wraps s to width using lipgloss, which is grapheme-aware.
// Preserves explicit newlines by rendering each paragraph separately.
func wrapText(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	style := lg.NewStyle().Width(width)
	var out []string
	for para := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		rendered := style.Render(para)
		// lipgloss trims trailing newlines; split back into lines.
		out = append(out, strings.Split(rendered, "\n")...)
	}
	return out
}

// indentLines prefixes a vertical rail per nesting level, so depth>0
// (sub-agent) output reads as a framed, nested block.
func indentLines(lines []string, depth int) []string {
	if depth <= 0 {
		return lines
	}
	return prefixLines(lines, strings.Repeat("⇢ ", depth))
}

// toolResultMaxLines caps how much of a tool's output the expanded row
// shows (the full result is still in the model's context).
const toolResultMaxLines = 40

func contentWidth(w int) int {
	return max(1, w)
}

// stripWide drops emoji, variation selectors, and ZWJ from display text.
// It's the fallback for terminals without mode 2027 (Unicode core): there,
// renderer and terminal disagree on emoji width — a single emoji can occupy
// 1 or 2 cells depending on the font — which desyncs the cell grid and
// bleeds one row into the neighbouring pane (a missing right border). When
// 2027 is negotiated, drawTimeline keeps emoji instead (widths agree).
// BMP line-art/dingbat glyphs (▌ │ ✓ ✗ • °) are width-1 in both tables and
// survive; only astral emoji + selectors go.
func stripWide(s string) string {
	hasWide := false
	for _, r := range s {
		if isWideGrapheme(r) {
			hasWide = true
			break
		}
	}
	if !hasWide {
		return s // common case: nothing to strip, no allocation
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !isWideGrapheme(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isWideGrapheme(r rune) bool {
	switch {
	case r == 0x200D, // zero-width joiner
		r >= 0xFE00 && r <= 0xFE0F,   // variation selectors (incl. VS16)
		r >= 0x1F000 && r <= 0x1FAFF: // astral emoji / pictographs / symbols
		return true
	}
	return false
}

func prefixLines(lines []string, prefix string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = prefix + l
	}
	return out
}
