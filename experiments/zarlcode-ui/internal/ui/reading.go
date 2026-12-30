package ui

import (
	"math"
	"strings"
)

// A viewport belongs to the open conversation, not to the shared list. A
// message index remains stable when earlier messages wrap to different widths.
type readingState struct {
	focus, owner, selection string
	anchor, end             readingPoint
	top                     readingPoint
	fraction, detailY       float64
	detached                bool
	draftAnchor, draftCaret int
}

type readingPoint struct {
	row, offset, message, call, diff, fold int
	paragraph, bytes                       int
}

func locatePoint(rows []line, point textPoint) readingPoint {
	row := rows[point.row]
	p := readingPoint{row: point.row, offset: point.offset, message: row.message, call: row.call, diff: row.diffMessage, fold: row.fold}
	if p.message == 0 {
		return p
	}
	p.bytes = point.offset
	for i := point.row; i > 0 && rows[i-1].message == p.message; i-- {
		if !rows[i].soft {
			p.paragraph++
		} else if p.paragraph == 0 {
			p.bytes += len(rows[i-1].text)
		}
	}
	return p
}

func (p readingPoint) resolve(rows []line) textPoint {
	fallback := textPoint{p.row, p.offset}
	if p.message == 0 {
		if p.call == 0 && p.diff == 0 && p.fold == 0 {
			return fallback
		}
		if p.row < len(rows) && rows[p.row].call == p.call && rows[p.row].diffMessage == p.diff && rows[p.row].fold == p.fold {
			return fallback
		}
		for i, row := range rows {
			if row.call == p.call && row.diffMessage == p.diff && row.fold == p.fold {
				return textPoint{i, p.offset}
			}
		}
		return fallback
	}
	paragraph := -1
	for i, row := range rows {
		if row.message != p.message {
			continue
		}
		if !row.soft || paragraph < 0 {
			paragraph++
		}
		if paragraph != p.paragraph {
			continue
		}
		if p.bytes < len(row.text) || i+1 == len(rows) || !rows[i+1].soft {
			return textPoint{i, min(p.bytes, len(row.text))}
		}
		p.bytes -= len(row.text)
	}
	return fallback
}

func (c *chats) rememberFocus() {
	switch id := c.inspector.ui.Focused(); id {
	case "draft", "conversation", "inspect-body", "changed-files", "inspector-items", "process-list", "terminal-screen", "preview-url":
		c.items[c.current].reader.focus = id
	}
}

func (c *chats) saveReading() {
	s := &c.items[c.current]
	c.rememberFocus()
	view := readingState{focus: s.reader.focus}
	view.draftAnchor, view.draftCaret, _ = c.inspector.ui.Selection("draft")
	root := c.document.Root()
	if len(c.lines) > 0 && root.ContentHeight > 0 && !c.followTail(false) {
		row, part := math.Modf(max(0, root.ScrollY) * float64(len(c.lines)) / root.ContentHeight)
		view.top = locatePoint(c.lines, textPoint{row: min(int(row), len(c.lines)-1)})
		view.fraction, view.detached = part, true
	}
	if c.inspector.visible.Get() && s.tab != InspectorTabs.PROCESSES {
		view.detailY = c.inspector.view.Root().ScrollY
	}
	if c.mark.available.Get() && !c.mark.dragging {
		rows := c.lines
		if c.mark.owner == "inspect-body" {
			rows = c.inspector.rows
		}
		a, b := c.mark.bounds()
		if b.row < len(rows) {
			view.owner = c.mark.owner
			view.anchor, view.end = locatePoint(rows, a), locatePoint(rows, b)
			view.selection = c.selectedText()
		}
	}
	s.reader = view
}

func (c *chats) restoreReading(switching bool) {
	s := &c.items[c.current]
	view := s.reader
	u := c.inspector.ui
	var scrollY float64
	if view.detached && len(c.lines) != 0 {
		top := view.top.resolve(c.lines)
		scrollY = (float64(top.row) + view.fraction) * conversationRowHeight * u.TextScale()
		_ = u.ScrollTo("conversation", 0, scrollY)
	}
	if c.inspector.visible.Get() && s.tab != InspectorTabs.PROCESSES {
		_ = u.ScrollTo("inspect-body", 0, view.detailY)
	}
	if view.selection != "" && u.Visible(view.owner) {
		rows := c.lines
		if view.owner == "inspect-body" {
			rows = c.inspector.rows
		}
		c.mark.owner = view.owner
		c.mark.anchor, c.mark.end = view.anchor.resolve(rows), view.end.resolve(rows)
		if c.selectedText() == view.selection {
			c.mark.available.Set(true)
		} else {
			c.mark.clear()
		}
	}
	s.reader.selection = ""
	// Focusing a virtual list can reveal its selected row. Reapply the saved
	// offset after focus only if this is still the intended destination.
	if switching || view.detached {
		slot := c.current
		u.Post(func() {
			if slot != c.current || c.startPage.shown.Get() || c.settings.shown.Get() {
				return
			}
			if switching && view.focus != "" && u.Visible(view.focus) {
				u.FocusWidget(view.focus)
			}
			if switching && view.focus == "draft" && c.draft.Get() == c.items[slot].draft {
				_ = u.SetSelection("draft", view.draftAnchor, view.draftCaret)
			}
			if view.detached {
				_ = u.ScrollTo("conversation", 0, scrollY)
			}
		})
	}
}

// Use exactly the same text for selection restoration and clipboard writes.
func (c *chats) selectedText() string {
	s := &c.mark
	a, b := s.bounds()
	n := len(c.lines)
	if s.owner == "inspect-body" {
		n = len(c.inspector.rows)
	}
	if a.row < 0 || b.row >= n {
		return ""
	}
	var out strings.Builder
	for i := a.row; i <= b.row; i++ {
		row := c.textRow(s.owner, i)
		if i != a.row && !row.soft {
			out.WriteByte('\n')
		}
		lo, hi := s.slice(i, row.text)
		out.WriteString(row.text[lo:hi])
	}
	return out.String()
}
