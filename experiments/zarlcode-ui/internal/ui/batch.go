package ui

import (
	"fmt"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

func (g ActivityRow) outcome() string {
	var parts []string
	if g.Failures > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", g.Failures))
	} else if g.Status == ActivityStates.FAILED {
		parts = append(parts, "program failed")
	}
	if g.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", g.Skipped))
	}
	if g.Running > 0 || g.Status == ActivityStates.RUNNING {
		parts = append(parts, "running")
	}
	if len(parts) == 0 {
		return g.Status.String()
	}
	return strings.Join(parts, " · ")
}

// The virtual list is shared, but its occurrence handles are local to one
// thread. FluidUI may request labels before a visibility binding is flushed.
// Retire the rows synchronously, not just the widget's visibility.
func (i *inspector) clearBatch() {
	i.members = nil
	if i.batch.Count() != 0 {
		i.batch.SetCount(0)
	}
	i.showBatch.Set(false)
	i.showParent.Set(false)
}

// Follow a program as a unit rather than replacing the inspector each time
// another child emits an event. A shell run has no separate parent operation.
func (c *chats) syncBatch() int {
	i := &c.inspector
	s := &c.items[c.current]
	latest := s.thread.LatestCall()
	id := s.pinned
	position := "following"
	if id == 0 {
		id = latest
		group := i.groups[id]
		if child := group.singleOperation(&s.thread); child != 0 {
			id = child
		} else if group.Header && s.thread.Tool(group.Group).Name == "program" {
			id = group.Group
		}
	} else {
		position = fmt.Sprintf("held #%d", id)
		if latest != s.heldAt && latest != id {
			position += " · new activity"
		}
	}
	group := i.groups[id]
	i.held.Set(s.pinned != 0)
	i.showParent.Set(group.Header && group.Group != id && s.thread.Tool(group.Group).Name == "program")
	show := group.Header && group.singleOperation(&s.thread) == 0
	i.showBatch.Set(show)
	i.members = group.Members
	if group.Header && s.pinned == 0 {
		position += " · " + group.outcome()
	}
	i.position.Set(position)
	// A single-operation wrapper still needs a parent link, but no list.
	count := 0
	if show {
		count = len(i.members)
	}
	follow := s.pinned == 0 && count > i.batch.Count() && atProcessEnd(i.batch.Root())
	if i.batch.Count() != count {
		i.batch.SetCount(count)
	}
	if !show {
		return id
	}
	for index, member := range i.members {
		if member == id {
			if i.batch.Selected() != index || i.cache.id != id || i.cache.session != c.current {
				i.batch.Select(index)
			}
			break
		}
	}
	if follow {
		// Reveal the newest child without selecting it in place of the program.
		i.batchScroll.follow(i.batch)
	}
	return id
}

// All row consumers, including the parent action, must resolve handles
// against the same published session. A delayed event for a retired row is inert.
func (c *chats) batchMember(index int) int {
	i := &c.inspector
	if i.cache.session != c.current || index < 0 || index >= len(i.members) {
		return 0
	}
	id := i.members[index]
	if id < 1 || id > c.items[c.current].thread.CallCount() {
		return 0
	}
	return id
}

func (c *chats) batchItem(index int) (string, string, ActivityState) {
	id := c.batchMember(index)
	parent := c.batchMember(0)
	if id == 0 || parent == 0 {
		return "", "", ActivityStates.UNKNOWN
	}
	t := &c.items[c.current].thread
	if index == 0 && t.Tool(parent).Name == "program" {
		g := c.inspector.groups[id]
		return "batch · " + g.Summary, g.outcome(), g.Status
	}
	call := t.Tool(id)
	name := summary(call)
	if index > 0 && t.Tool(parent).Name == "program" {
		name = "  ↳ " + name
	}
	return name, callStatus(call), callState(call)
}

// Keep sibling navigation separate from the selectable, copyable detail text.
func (c *chats) batchRows() f.Element {
	i := &c.inspector
	choose := func(index int) {
		if id := c.batchMember(index); id != 0 {
			c.pinCall(id)
		}
	}
	return f.NewVirtualList(f.VirtualListOptions{
		RowHeight: rowHeightCompact, FontFamily: f.MonospaceFont,
		AccessibleLabel: func(index int) string {
			name, status, _ := c.batchItem(index)
			if name == "" {
				return ""
			}
			return name + " · " + status
		},
		OnSelect: choose, OnActivate: choose,
		Paint: func(r *f.Renderer, index int, b f.Rect, state f.VirtualRowState) {
			name, status, outcome := c.batchItem(index)
			if name == "" {
				return
			}
			if state.Selected {
				r.Fill(b, 2, selection)
			} else if state.Hovered {
				r.Fill(b, 2, graphite)
			}
			visual := visualStatus(outcome)
			status = visual.Glyph + " " + status
			b.X += spaceSM
			b.W = max(0, b.W-2*spaceSM)
			statusWidth := rendererTextWidth(r, toolMetaSize, toolMetaWeight)
			width := min(statusWidth(status), b.W*0.55)
			status, _ = fitToolText(status, width, statusWidth)
			target := b
			target.W = max(0, b.W-width-spaceSM)
			name, _ = fitToolText(name, target.W, rendererTextWidth(r, toolTextSize, toolTextWeight))
			if target.W > 0 {
				r.Clip(target, 0, func() { r.Text(target, name, toolTextSize, toolTextWeight, ink, false) })
			}
			b.X += b.W - width
			b.W = width
			if b.W > 0 {
				r.Clip(b, 0, func() { r.Text(b, status, toolMetaSize, toolMetaWeight, visual.Color, false) })
			}
		},
	}).ID("activity-calls").Into(&i.batch).Height(f.TextPx(4 * rowHeightCompact)).BindVisible(i.showBatch)
}
