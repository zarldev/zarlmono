package ui

import (
	"math"
	"time"

	"github.com/rivo/uniseg"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

type textPoint struct{ row, offset int }

type textRange struct {
	owner       string
	anchor, end textPoint
	dragging    bool
	diffPress   int // recorded change whose link captured a pointer press
	available   *f.Property[bool]
}

func (s *textRange) clear() {
	s.owner = ""
	s.anchor, s.end = textPoint{}, textPoint{}
	s.dragging = false
	s.diffPress = 0
	s.available.Set(false)
}

func (s *textRange) bounds() (textPoint, textPoint) {
	a, b := s.anchor, s.end
	if a.row > b.row || a.row == b.row && a.offset > b.offset {
		return b, a
	}
	return a, b
}

func (c *chats) textRow(owner string, index int) line {
	if owner == "inspect-body" {
		return c.inspector.rows[index]
	}
	row := c.lines[index]
	if row.call != 0 {
		row.text = c.toolRow(row)
	}
	return row
}

func (c *chats) copyText(u *f.UI, text string) bool {
	if u.Clipboard == nil || u.Clipboard.WriteText(text) != nil {
		c.status.Set("clipboard unavailable")
		return false
	}
	u.Announce("Copied")
	if !c.mark.available.Get() {
		c.status.Set("copied")
	}
	return true
}

func (c *chats) copySelection(u *f.UI) {
	s := &c.mark
	if !s.available.Get() {
		return
	}
	text := c.selectedText()
	if text == "" {
		s.clear()
		return
	}
	if c.copyText(u, text) {
		button, _ := u.Lookup("copy-selection")
		button.Icons.Leading = lucide.Check
		c.cues.copyUntil = time.Now().Add(900 * time.Millisecond)
	} else {
		c.resetCopy()
	}
}

func (s *textRange) slice(index int, text string) (int, int) {
	a, b := s.bounds()
	if index < a.row || index > b.row {
		return 0, 0
	}
	lo, hi := 0, len(text)
	if index == a.row {
		lo = min(hi, a.offset)
	}
	if index == b.row {
		hi = min(hi, b.offset)
	}
	return lo, hi
}

// The row painters use the same monospace face, with larger headings and
// smaller inline code. Snap to graphemes, never to partial UTF-8 characters.
func textOffset(row line, x, size, scale float64) int {
	runs := row.spans
	if len(runs) == 0 {
		runs = []span{{text: row.text, runStyle: runStyle{size: size}}}
	}
	pos := 0
	for _, run := range runs {
		g := uniseg.NewGraphemes(run.text)
		for g.Next() {
			w := float64(g.Width()) * run.size * 0.6 * scale
			if x < w/2 {
				return pos
			}
			x -= w
			pos += len(g.Str())
		}
	}
	return pos
}

func (s *textRange) paint(r *f.Renderer, owner string, index int, row line, b f.Rect, size float64, weight int) {
	if s.owner != owner || s.anchor == s.end {
		return
	}
	lo, hi := s.slice(index, row.text)
	if hi <= lo {
		return
	}
	width := func(end int) float64 {
		if len(row.spans) == 0 {
			w, _ := r.Measure(row.text[:end], size, weight)
			return w
		}
		var x float64
		for _, run := range row.spans {
			if end <= 0 {
				break
			}
			w, _ := r.Measure(run.text[:min(len(run.text), end)], run.size, run.weight)
			x += w
			end -= len(run.text)
		}
		return x
	}
	x := width(lo)
	r.Fill(f.Rect{X: b.X + x, Y: b.Y, W: max(0, width(hi)-x), H: b.H}, 1, selection)
}

// Capture on the content surface, leaving the parent's scrollbar and keyboard
// navigation intact. A click activates on release; a drag never activates.
func (c *chats) selectable(u *f.UI, list *f.VirtualList, owner string, pad float64) {
	content, _ := u.Lookup(owner + "::rows")
	cursor := f.CursorText
	content.CursorOverride = &cursor
	content.OnPointer = func(e f.PointerEvent) bool {
		s := &c.mark
		if e.Phase == f.PointerCancel || list.Count() == 0 {
			s.clear()
			return true
		}
		if e.Phase != f.PointerPress && ((!s.dragging && s.diffPress == 0) || s.owner != owner) {
			return false
		}
		h := e.Bounds.H / float64(list.Count())
		idx := max(0, min(list.Count()-1, int(math.Floor(e.Y/h))))
		row := c.textRow(owner, idx)
		detail := owner == "inspect-body"
		size, weight := row.textStyle(detail)
		scale := u.TextScale()
		inset := pad + row.patch.inset(scale)
		if !detail && (row.diffMessage != 0 || s.diffPress != 0) {
			rowBounds := f.Rect{Y: float64(idx) * h, W: e.Bounds.W, H: h}
			link := row.diffLinkBounds(rowBounds, scale)
			inside := row.diffMessage != 0 && link.W > 0 && link.Contains(e.X, e.Y)
			if e.Phase == f.PointerPress && inside {
				s.clear()
				s.owner, s.diffPress = owner, row.diffMessage
				list.Select(idx)
				u.FocusWidget(owner)
				return true
			}
			if s.diffPress != 0 && e.Phase != f.PointerPress {
				if e.Phase == f.PointerRelease {
					activate := inside && s.diffPress == row.diffMessage
					s.clear()
					if activate {
						c.activateLine(idx)
					}
				}
				return true
			}
			if row.diffMessage != 0 {
				inset = conversationTextInset + link.W + spaceXS
			}
		}
		inspectAction := !detail && row.hasInspectAction()
		trailing := pad
		if inspectAction {
			trailing = toolInspectReserve(e.Bounds.W, scale)
		}
		x := e.X - inset
		var offset int
		if (detail && (c.inspector.tool.Get() || row.patch.gutter) || !detail && row.isTool()) && len(row.spans) == 0 {
			measure := uiMonoTextWidth(u, size, weight)
			width := e.Bounds.W - inset - trailing
			text := row.text
			if !detail {
				_, end := fitToolText(text, width, measure)
				text = text[:end]
			}
			offset = toolTextOffset(text, min(x, width), measure)
		} else {
			offset = textOffset(row, x, size, scale)
		}
		point := textPoint{idx, offset}
		if e.Phase == f.PointerPress {
			s.clear()
			if owner == "conversation" && c.stream.easing {
				root := list.Root()
				_ = u.ScrollTo(owner, root.ScrollX, root.ScrollY)
				c.stream.easing = false
			}
			s.owner, s.anchor, s.dragging = owner, point, true
			list.Select(idx)
			u.FocusWidget(owner)
		}
		s.end = point
		s.available.Set(s.anchor != point)
		if e.Phase == f.PointerRelease {
			s.dragging = false
			if s.anchor == point {
				s.clear()
				if inspectAction && e.X > e.Bounds.W-trailing {
					c.pinCall(row.call)
					return true
				}
				if owner == "inspect-body" && row.detailAction() {
					c.activateDetail(idx)
				} else if row.copyText != "" {
					c.copyText(u, row.copyText)
				} else if owner == "conversation" && row.diffMessage == 0 {
					c.activateLine(idx)
				}
			}
		}
		return true
	}
}
