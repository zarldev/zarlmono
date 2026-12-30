package ui

import (
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

// Only the foreground reply is animated. The runner and transcript never
// wait for presentation, and committed rows always use the complete answer.
type replyDisplay struct {
	rows                    []line
	parsed, visible, total  int
	stable                  int // reveal limit while the last word may still wrap
	layout, frame, deadline time.Time
	easing                  bool
}

const replyFrame = 16 * time.Millisecond

func (c *chats) followTail(force bool) bool {
	if c.mark.owner == "conversation" {
		return false
	}
	if force {
		return true
	}
	if c.committed < 0 {
		return false
	}
	// A partially visible last row is not the bottom. Respect even a small
	// deliberate scroll back, but keep following our own downward animation.
	root := c.document.Root()
	if root.ScrollY+root.Bounds.H >= root.ContentHeight-0.5 {
		return true
	}
	if !c.stream.easing {
		return false
	}
	state, err := c.inspector.ui.ScrollState(root.ID)
	return err == nil && state.Active && state.Velocity.Y >= 0
}

func (c *chats) publishLines(follow, animate bool) {
	c.empty.Set(len(c.lines) == 0)
	count := len(c.lines)
	previous := c.document.Count()
	if previous != count {
		c.document.SetCount(count)
	}
	if follow || count == 0 {
		c.latest.Set(false)
	}
	if !follow || count == 0 {
		return
	}
	c.scrollReplyEnd(animate && count > previous)
}

// The reader can scroll back even after a turn has finished. Track the
// actual viewport rather than requiring a new message to reveal the arrow.
func (c *chats) tickLatest() bool {
	root := c.document.Root()
	visible := root.Bounds.H > 0 && root.ScrollY+root.Bounds.H < root.ContentHeight-0.5 && !c.followTail(false)
	if c.latest.Get() == visible {
		return false
	}
	c.latest.Set(visible)
	return true
}

func (c *chats) jumpToLatest() {
	if c.mark.owner == "conversation" {
		c.mark.clear()
	}
	c.scrollReplyEnd(true)
	if !c.stream.easing {
		c.latest.Set(false)
	}
}

func (c *chats) scrollReplyEnd(animate bool) {
	root := c.document.Root()
	remaining := root.ContentHeight - root.Bounds.H - root.ScrollY
	// Ease short catch-ups; never animate through screens of old history.
	if animate && !c.inspector.ui.ReducedMotion && remaining > 0 && remaining <= root.Bounds.H &&
		c.inspector.ui.ScrollToSmooth(root.ID, 0, root.ContentHeight) == nil {
		c.stream.easing = true
		return
	}
	c.stream.easing = false
	c.document.Reveal(c.document.Count() - 1)
}

func (c *chats) streamFrame() bool {
	reply := c.items[c.current].thread.Reply()
	s := &c.stream
	if reply == "" || (s.parsed == len(reply) && s.visible >= s.total) {
		return false
	}
	follow := c.followTail(false)
	if s.parsed == 0 {
		c.controls()
	}
	if !c.showReply(reply, false) {
		return false
	}
	c.publishLines(follow && c.document.Count() != len(c.lines), true)
	return true
}

// A word that starts in the last few columns can move in its entirety on
// the next delta. Hold just that unfinished word for at most one reveal window.
func (s *replyDisplay) stableEnd(reply string, columns int) int {
	last := s.rows[len(s.rows)-1]
	if last.code || last.heading || strings.HasSuffix(reply, " ") || strings.HasSuffix(reply, "\n") {
		return s.total
	}
	split := strings.LastIndexByte(last.text, ' ')
	if split <= 0 || columns-ansi.StringWidth(last.text[:split+1]) > 12 {
		return s.total
	}
	return max(s.visible, s.total-len(last.text)+split)
}

// Lay out the full received text once per two frames. Only the reveal boundary
// changes in between; subsequent chunks reuse the same Markdown path.
func (c *chats) showReply(reply string, immediate bool) bool {
	now := time.Now()
	s := &c.stream
	immediate = immediate || c.inspector.ui.ReducedMotion
	if !immediate && now.Sub(s.frame) < replyFrame/2 {
		return false
	}
	if s.parsed != len(reply) && (immediate || now.Sub(s.layout) >= 2*replyFrame) {
		c.lines = c.lines[:c.boundary]
		c.message("zarlcode", reply)
		for i := c.boundary; i < len(c.lines); i++ {
			c.lines[i].message = c.committed + 1
		}
		s.rows = append(s.rows[:0], c.lines[c.boundary:]...)
		s.layout, s.parsed = now, len(reply)
		s.total = 0
		for _, row := range s.rows[1:] {
			s.total += len(row.text) + 1
		}
		s.stable = s.stableEnd(reply, c.columns)
		s.deadline = now.Add(4 * replyFrame)
	} else if s.visible >= s.total {
		return false
	}
	s.frame = now
	if immediate || s.visible >= s.total || !now.Before(s.deadline) {
		s.visible = s.total
	} else {
		frames := 1 + int(s.deadline.Sub(now)/replyFrame)
		step := max(1, (s.total-s.visible+frames-1)/frames)
		s.visible = min(s.stable, s.visible+step)
	}
	c.renderReply()
	return true
}

// Reuse cached immutable row data; never modify a full row when revealing its prefix.
func (c *chats) renderReply() {
	s := &c.stream
	c.lines = c.lines[:c.boundary]
	if s.visible >= s.total {
		c.lines = append(c.lines, s.rows...)
		return
	}
	remaining := s.visible
	for i := 1; i < len(s.rows); i++ {
		row := s.rows[i]
		if remaining > len(row.text) {
			remaining -= len(row.text) + 1
			continue
		}
		c.lines = append(c.lines, s.rows[:i]...)
		if remaining > 0 {
			c.lines = append(c.lines, partialLine(row, remaining))
		}
		return
	}
}

// Keep the accessible text, copied text and rendered runs on the same
// grapheme boundary, including combining characters and emoji sequences.
func partialLine(row line, budget int) line {
	g := uniseg.NewGraphemes(row.text)
	end := 0
	for end < budget && g.Next() {
		_, end = g.Positions()
	}
	row.text = row.text[:end]
	spans := row.spans
	row.spans = nil
	for _, part := range spans {
		if end == 0 {
			break
		}
		part.text = part.text[:min(end, len(part.text))]
		row.spans = append(row.spans, part)
		end -= len(part.text)
	}
	return row
}
