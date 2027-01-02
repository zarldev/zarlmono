package ui

import (
	"image/color"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Lines are display-only. The runner keeps the original, unwrapped messages.
type line struct {
	text                        string
	message                     int // One-based transcript block, including the in-flight reply.
	legacyTool                  bool
	tint                        color.NRGBA
	heading, prompt, code, soft bool
	call, group, controlID      int
	fold                        int    // display-only message group, never an inspector occurrence
	agentLink                   string // detail row pointing to another run in this conversation
	groupHeader, foldOpen       bool
	section, path               string
	diffAdded, diffRemoved      string
	patch                       patchRow
	diffMessage                 int // one-based history index of a recorded change, zero otherwise
	imageRow                    int // one-based strip of an expanded PNG
	attachPreview               bool
	spans                       []span
	copyText                    string
}

func (c *chats) reflow() {
	width := c.width - 90
	if c.inspectorDividerVisible() {
		width -= c.inspectorWidth() + paneDividerWidth
	}
	if c.sidebar.Get() {
		width -= c.sidebarWidth()
	}
	if c.sidebarDividerVisible() {
		width -= paneDividerWidth
	}
	columns := max(20, int(float64(width)/(10*c.inspector.ui.TextScale())))
	if c.columns == columns {
		return
	}
	c.saveReading()
	c.columns = columns
	c.rebuild()
	c.restoreReading(false)
}

func (c *chats) message(who, text string) {
	// Keep tool activity dense and visually separate from assistant prose.
	switch who {
	case "mode":
		change := strings.Join(strings.Fields(ansi.Strip(text)), " ")
		c.lines = append(c.lines, line{text: ansi.Truncate("⇄  "+change, c.columns, "…"), tint: mauve, heading: true})
		return
	case "tool", "result", "failed":
		shade := steel
		switch who {
		case "result":
			shade = sage
		case "failed":
			shade = salmon
		}
		summary := who + "  /  " + strings.Join(strings.Fields(ansi.Strip(text)), " ")
		c.lines = append(c.lines, line{text: summary, tint: shade, heading: true, code: true, legacyTool: true})
		return
	}
	prompt := who == "you"
	shade := mauve
	if prompt {
		shade = steel
	} else if who == "session" {
		shade = amber
	}
	role := who
	switch who {
	case "you":
		role = "You"
	case "zarlcode":
		role = "Zarlcode"
	case "session":
		role = "Session"
	}
	c.lines = append(c.lines, line{text: role, heading: true, prompt: prompt, tint: shade})
	clean := strings.ReplaceAll(ansi.Strip(text), "\t", "    ")
	if who == "zarlcode" {
		c.lines = append(c.lines, markdownRows(clean, c.columns)...)
		return
	}
	code := who == "diff"
	for raw := range strings.SplitSeq(clean, "\n") {
		var wrapped string
		if code {
			wrapped = ansi.Hardwrap(raw, c.columns, true)
		} else {
			wrapped = ansi.Wrap(raw, c.columns, "")
		}
		soft := false
		for part := range strings.SplitSeq(wrapped, "\n") {
			// Keep whitespace removed by word wrapping in the copied text.
			if before, after, ok := strings.Cut(raw, part); ok {
				if soft && strings.TrimSpace(before) == "" {
					c.lines[len(c.lines)-1].text += before
				}
				raw = after
			}
			c.lines = append(c.lines, line{text: part, prompt: prompt, tint: ink, code: code, soft: soft})
			soft = true
		}
	}
	c.lines = append(c.lines, line{})
}

// The inline diff link and the selectable path share one row. Keep its hit
// area in sync with the label width, including large diffs and text scaling.
func (l line) diffLinkWidth(scale float64) float64 {
	return (60 + float64(len(l.diffAdded)+len(l.diffRemoved))*8) * scale
}

func (l line) diffLinkBounds(b f.Rect, scale float64) f.Rect {
	b.X += conversationTextInset
	b.W = max(0, min(l.diffLinkWidth(scale), b.W-2*conversationTextInset))
	return b
}

func (c *chats) paintDiffLink(r *f.Renderer, row line, b f.Rect, state f.VirtualRowState) float64 {
	link := row.diffLinkBounds(b, r.TextScale())
	x, y := c.inspector.ui.PointerPosition()
	if state.Focused || link.Contains(x, y) {
		r.Fill(f.Rect{X: link.X, Y: link.Y + link.H - 2, W: link.W, H: 1}, 0, focus)
	}
	r.Clip(link, 0, func() {
		r.Text(link, "↳ diff", toolMetaSize, toolHeadWeight, steel, false)
		if row.diffAdded == "" {
			return
		}
		next := link
		next.X += 52 * r.TextScale()
		r.Text(next, row.diffAdded, toolMetaSize, toolMetaWeight, sage, false)
		next.X += float64(len(row.diffAdded)+1) * 8 * r.TextScale()
		r.Text(next, row.diffRemoved, toolMetaSize, toolMetaWeight, salmon, false)
	})
	return conversationTextInset + link.W + spaceXS
}

// Count changed lines only within unified diff hunks, not the file headers.
func (l *line) diffStats(diff string) {
	var added, removed int
	inHunk := false
	for text := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(text, "@@ "):
			inHunk = true
		case strings.HasPrefix(text, "diff --git "):
			inHunk = false
		case inHunk && strings.HasPrefix(text, "+"):
			added++
		case inHunk && strings.HasPrefix(text, "-"):
			removed++
		}
	}
	if added+removed > 0 {
		l.diffAdded = "+" + strconv.Itoa(added)
		l.diffRemoved = "-" + strconv.Itoa(removed)
	}
}

func (c *chats) paintLine(r *f.Renderer, index int, b f.Rect, state f.VirtualRowState) {
	l := c.lines[index]
	if l.imageRow != 0 {
		c.paintImage(r, b, l.imageRow)
		return
	}
	var outcome ActivityState
	if l.call != 0 {
		l.text = c.toolRow(l)
		outcome = callState(c.items[c.current].thread.Tool(l.call))
		if l.groupHeader {
			outcome = c.inspector.groups[l.call].Status
		}
		l.tint = steel
		if outcome == ActivityStates.FAILED || outcome == ActivityStates.RUNNING || outcome == ActivityStates.SKIPPED {
			l.tint = visualStatus(outcome).Color
		} else if l.section != "" {
			l.tint = ink
		}
	}
	switch {
	case l.prompt:
		r.Fill(b, 0, raised)
		r.Fill(f.Rect{X: b.X, Y: b.Y, W: 2, H: b.H}, 0, steel)
	case l.call != 0:
		// Tool history is quieter than prose; status and focus occupy the gutter.
		r.Fill(b, 0, raised)
		if until, ok := c.cues.toolWaves[l.call]; ok && l.section == "" && !c.inspector.ui.ReducedMotion {
			remaining := until - c.inspector.ui.AnimationTime
			switch outcome {
			case ActivityStates.DONE:
				paintWave(r, b, sage, remaining)
			case ActivityStates.FAILED:
				paintWave(r, b, salmon, remaining)
			}
		}
		if l.section == "" {
			status := l.tint
			if status == steel {
				status = sage
			}
			r.Fill(f.Rect{X: b.X + 4, Y: b.Y + 6, W: 2, H: b.H - 12}, 1, status)
			if c.items[c.current].pinned == l.call {
				r.Fill(f.Rect{X: b.X + 3, Y: b.Y + 3, W: 3, H: b.H - 6}, 1, focus)
			}
			// The trailing action has a separate hit target from inline disclosure.
			width := toolInspectReserve(b.W, r.TextScale())
			action := f.Rect{X: b.X + b.W - width, Y: b.Y, W: width - spaceXS, H: b.H}
			if action.W > 0 {
				shade := muted
				if action.Contains(c.inspector.ui.PointerPosition()) || state.Focused {
					r.Fill(action, spaceXS, selection)
					shade = ink
				}
				text, _ := fitToolText("Inspect", action.W, rendererTextWidth(r, toolMetaSize, toolMetaWeight))
				r.Clip(action, 0, func() { r.Text(action, text, toolMetaSize, toolMetaWeight, shade, true) })
			}
		}
	case l.code:
		r.Fill(b, 0, graphite)
	case l.heading:
		// Start the rule after the measured speaker label, including at large zoom.
		if l.text != "" {
			size, weight := l.textStyle(false)
			width, _ := r.Measure(l.text, size, weight)
			start := conversationTextInset + width + spaceMD
			if start < b.W {
				r.Fill(f.Rect{X: b.X + start, Y: b.Y + b.H/2, W: b.W - start, H: 1}, 0, graphite)
			}
		}
	}
	inset := float64(conversationTextInset)
	if l.diffMessage != 0 {
		inset = c.paintDiffLink(r, l, b, state)
	}
	trailing := float64(conversationTextInset)
	if l.hasInspectAction() {
		trailing = toolInspectReserve(b.W, r.TextScale())
	}
	b.X += inset
	b.W -= inset + trailing
	size, weight := l.textStyle(false)
	if l.isTool() {
		if b.W > 0 {
			text, _ := fitToolText(l.text, b.W, rendererTextWidth(r, size, weight))
			r.Clip(b, 0, func() {
				c.mark.paint(r, "conversation", index, l, b, size, weight)
				r.Text(b, text, size, weight, l.tint, false)
			})
		}
		return
	}
	c.mark.paint(r, "conversation", index, l, b, size, weight)
	if len(l.spans) > 0 {
		paintSpans(r, b, l.spans)
		return
	}
	if l.copyText != "" {
		r.Text(f.Rect{X: b.X + b.W - 48, Y: b.Y, W: 48, H: b.H}, "copy", 12, 600, steel, false)
	}
	if l.text != "" || l.heading {
		r.Text(b, l.text, size, weight, l.tint, false)
	}
}
