package ui

import (
	"fmt"
	"slices"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Visible rows are not session identities. PTYs and pending UI callbacks keep
// the same slot when an earlier conversation leaves the sidebar.
type sessionTabs struct {
	open             []int
	confirm          *f.Property[bool]
	warning          *f.Property[string]
	closing          int
	reordering       *f.Property[bool]
	dragRow, dropRow int
}

func (c *chats) selectTab(u *f.UI, slot int) {
	row := slices.Index(c.open, slot)
	if row < 0 {
		return
	}
	c.list.Select(row)
	c.switchTo(u, slot)
}

func (c *chats) appendTab(u *f.UI, item conversation, replace bool) {
	c.choose(u, c.insertTab(item, replace))
}

// Batch restores can add background tabs without changing workspace or focus.
func (c *chats) insertTab(item conversation, replace bool) int {
	slot := len(c.items)
	c.items = append(c.items, item)
	if replace {
		c.open[slices.Index(c.open, c.current)] = slot
	} else {
		c.open = append(c.open, slot)
	}
	c.syncTabs()
	return slot
}

func (c *chats) syncTabs() {
	c.dragRow, c.dropRow = -1, -1
	c.sessionCount.Set(fmt.Sprintf("%02d", len(c.open)))
	c.list.SetCount(len(c.open))
}

// Only take over the list's content surface while arranging sessions. The
// scrollbar and ordinary selection stay under FluidUI's control otherwise.
func (c *chats) setReordering(u *f.UI, on bool) {
	c.reordering.Set(on)
	c.dragRow, c.dropRow = -1, -1
	rows, _ := u.Lookup("sessions::rows")
	if !on {
		rows.OnPointer, rows.CursorOverride = nil, nil
		return
	}
	u.FocusWidget("sessions")
	cursor := f.CursorGrab
	rows.CursorOverride = &cursor
	rows.OnPointer = func(e f.PointerEvent) bool {
		// Captured coordinates include the scrolled offset. Reject releases
		// outside the viewport, even over an offscreen row of the same list.
		view, _ := u.Bounds("sessions")
		target := -1
		if view.Contains(u.PointerPosition()) && e.Bounds.Contains(e.X, e.Y) {
			target = int(e.Y / (e.Bounds.H / float64(len(c.open))))
		}
		switch e.Phase {
		case f.PointerPress:
			c.dragRow, c.dropRow = target, target
			cursor = f.CursorGrabbing
		case f.PointerMove:
			c.dropRow = target
		case f.PointerRelease, f.PointerCancel:
			from := c.dragRow
			c.dragRow, c.dropRow = -1, -1
			cursor = f.CursorGrab
			if e.Phase == f.PointerRelease {
				c.moveSession(u, from, target)
			}
		}
		return true
	}
}

func (c *chats) moveSession(u *f.UI, from, to int) {
	if from < 0 || from >= len(c.open) || to < 0 || to >= len(c.open) || from == to {
		return
	}
	slot := c.open[from]
	c.open = slices.Delete(c.open, from, from+1)
	c.open = slices.Insert(c.open, to, slot)
	// Select without firing OnSelect: a background drag must not switch tabs.
	c.list.Select(slices.Index(c.open, c.current))
	u.Announce(fmt.Sprintf("%s moved to position %d of %d", c.items[slot].title, to+1, len(c.open)))
}

func (c *chats) paintSessionGrip(r *f.Renderer, i int, b f.Rect) {
	shade := muted
	if i == c.dragRow {
		shade = focus
	}
	for x := range 2 {
		for y := range 3 {
			r.Fill(f.Rect{X: b.X + 4 + float64(x*5), Y: b.Y + b.H/2 - 8 + float64(y*5), W: 2, H: 2}, 1, shade)
		}
	}
	if c.dragRow >= 0 && i == c.dropRow && i != c.dragRow {
		y := b.Y
		if i > c.dragRow {
			y += b.H - 2
		}
		r.Fill(f.Rect{X: b.X, Y: y, W: b.W, H: 2}, 1, focus)
	}
}

func (c *chats) closeSessionDialog(u *f.UI) f.Element {
	c.confirm = f.NewProperty(false)
	c.warning = f.NewProperty("")
	return f.Dialog(
		label("", ink).BindText(c.warning).Truncate(),
		f.Text("Unsaved drafts, attachments, queued prompts and retry state will be discarded. Saved history and files are kept."),
		f.FlexRow(space(),
			f.Button("Cancel").ID("close-cancel").Variant(f.Ghost).CloseTarget("close-session-dialog"),
			f.Button("Discard and close").ID("close-confirm").OnClick(func() {
				c.confirm.Set(false)
				if c.closing == c.current {
					c.closeSelected(u, true)
				}
			}),
		).Gap(spaceSM),
	).ID("close-session-dialog").Title("Close this session?").BindOpen(c.confirm)
}

func (c *chats) closeBlocked() string {
	s := &c.items[c.current]
	switch {
	case c.processControlBusy():
		return "Wait for process control to finish before closing the session"
	case s.thread.Busy():
		return "Stop this turn before closing the session"
	case s.images.pending:
		return "Wait for image attachments to finish loading"
	case c.terminalInUse(c.current):
		return "Exit the session terminal before closing"
	}
	for _, p := range s.thread.Processes() {
		if p.Running {
			return "Stop background processes before closing this session"
		}
	}
	return ""
}

func (c *chats) requestClose(u *f.UI) { c.closeSelected(u, false) }

func (c *chats) closeSelected(u *f.UI, discard bool) {
	if reason := c.closeBlocked(); reason != "" {
		c.status.Set(reason)
		u.Announce(reason)
		return
	}
	old := c.current
	s := &c.items[old]
	if !discard && (c.draft.Get() != "" || s.images.active() || len(s.thread.Queued()) != 0 || s.thread.FailedPrompt() != "" || (s.thread.Len() > 0 && s.thread.SavedID() == "" && s.sourceID == "")) {
		c.closing = old
		c.warning.Set(s.title)
		c.confirm.Set(true)
		u.Post(func() { u.FocusWidget("close-cancel") })
		return
	}
	if err := c.terminal.remove(old); err != nil {
		c.status.Set("Cannot detach terminal display")
		return
	}
	if len(c.open) == 1 {
		binding := s.binding
		if binding.removed {
			binding = workspaceBinding{root: c.workspaces.base.Root, readOnly: c.workspaces.base.ReadOnly}
		}
		c.appendTab(u, conversation{title: "New session", binding: binding}, true)
	} else {
		row := slices.Index(c.open, old)
		c.open = slices.Delete(c.open, row, row+1)
		c.syncTabs()
		c.selectTab(u, c.open[min(row, len(c.open)-1)])
	}
	// switchTo has detached all virtual-list handles from the old thread.
	c.items[old].thread.Close()
	c.items[old] = conversation{}
	u.Announce("Session closed")
	u.Post(func() { u.FocusWidget("draft") })
}
