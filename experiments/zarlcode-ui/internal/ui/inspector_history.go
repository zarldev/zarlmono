package ui

import (
	"slices"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
)

// Store navigation identities, not copies of log cursors, running operations,
// mutable trees or widgets. One stack belongs to each open conversation.
type inspectorVisit struct {
	tab                      InspectorTab
	pinned, heldAt           int
	file, recorded           int
	filePinned               bool
	agent, process, gitChild string
	filter                   reviewFilter
	plan                     planFilter
	capability               capability.ID
	kind                     capability.Kind
	focus                    string
	offset                   float64
}

func (s *conversation) visit() inspectorVisit {
	return inspectorVisit{
		tab: s.tab, pinned: s.pinned, heldAt: s.heldAt,
		file: s.file, recorded: s.recordedMessage, filePinned: s.filePinned,
		agent: s.agentID, process: s.processID, gitChild: s.gitChild,
		filter: s.filter, plan: s.planFilter, capability: s.capabilityID, kind: s.catalogKind,
	}
}

func (c *chats) focusComposer(u *f.UI) {
	if !c.inspector.showChat.Get() {
		c.showInspector(false)
	}
	u.Post(func() { u.FocusWidget("draft") })
}

func (c *chats) cycleSession(u *f.UI, direction int, attention bool) {
	at := slices.Index(c.open, c.current)
	for range c.open {
		at = (at + direction + len(c.open)) % len(c.open)
		slot := c.open[at]
		if attention {
			if !c.items[slot].needsAttention() {
				continue
			}
			c.openAttention(slot)
		} else {
			c.choose(u, slot)
		}
		c.list.Reveal(at)
		u.Announce(c.items[slot].title)
		return
	}
	u.Announce("No open session needs attention")
}

func (c *chats) nextFailure(u *f.UI) {
	s := &c.items[c.current]
	n := s.thread.CallCount()
	// Start at the newest failure, then walk towards earlier occurrences.
	id := s.pinned
	if id == 0 && s.tab == InspectorTabs.REVIEW {
		id = s.filter.call
	}
	for range n {
		if id <= 1 {
			id = n
		} else {
			id--
		}
		call := s.thread.Tool(id)
		if call.Done && callFailed(call) && !call.IsControl() && !call.IsPlan() {
			c.pinCall(id)
			u.Post(func() { u.FocusWidget("inspect-body") })
			return
		}
	}
	if s.failedProcess != "" {
		c.openAttention(c.current)
		return
	}
	u.Announce("No failed calls in this session")
}

// Inspect only the last completed turn. Older evidence remains searchable
// through Review, but should not flag a session after a successful retry.
func (s *conversation) settledFailure() int {
	if s.thread.Status() == "stopped" {
		return 0
	}
	for i := s.thread.Len() - 1; i >= 0; i-- {
		who, _ := s.thread.Message(i)
		if who == "you" {
			break
		}
		if id := s.thread.CallAt(i); id > 0 && callFailed(s.thread.Tool(id)) {
			return id
		}
	}
	return 0
}

func (c *chats) rememberInspector() {
	s := &c.items[c.current]
	if !c.inspector.visible.Get() {
		return
	}
	last := s.presented
	if last.tab == InspectorTabs.AGENTS && last.agent == "" && c.inspector.showRun.Get() {
		last.agent = c.inspector.activeRun.ID
	}
	last.focus = c.inspector.ui.Focused()
	last.offset = c.inspector.view.Root().ScrollY
	if len(s.trail) == 32 {
		s.trail = slices.Delete(s.trail, 0, 1)
	}
	s.trail = append(s.trail, last)
}

func (c *chats) inspectorBack(u *f.UI) {
	s := &c.items[c.current]
	if len(s.trail) == 0 {
		u.Announce("No previous inspector view")
		return
	}
	v := s.trail[len(s.trail)-1]
	s.trail = s.trail[:len(s.trail)-1]
	s.tab, s.pinned, s.heldAt = v.tab, v.pinned, v.heldAt
	s.file, s.recordedMessage, s.filePinned = v.file, v.recorded, v.filePinned
	s.agentID, s.processID, s.gitChild = v.agent, v.process, v.gitChild
	s.filter, s.planFilter = v.filter, v.plan
	s.capabilityID, s.catalogKind = v.capability, v.kind
	if v.tab == InspectorTabs.GIT {
		c.refreshGit("")
	}
	c.showInspector(true)
	slot := c.current
	u.Post(func() {
		if c.current != slot || c.items[slot].tab != v.tab || !c.inspector.visible.Get() {
			return
		}
		if v.tab != InspectorTabs.PROCESSES && u.Visible("inspect-body") {
			_ = u.ScrollTo("inspect-body", 0, v.offset)
		}
		if v.focus != "" && u.Visible(v.focus) {
			u.FocusWidget(v.focus)
		}
	})
}

func (s *conversation) needsAttention() bool {
	return s.nameError || s.failedProcess != "" || s.failedCall != 0 ||
		!s.thread.Busy() && (s.activity.queued > 0 || s.thread.FailedPrompt() != "" && s.thread.Status() != "stopped")
}

// The picker and the keyboard use the same route. Looking at a failure is
// not a retry and must not dequeue a prompt or erase the underlying evidence.
func (c *chats) openAttention(slot int) {
	u := c.inspector.ui
	c.choose(u, slot)
	s := &c.items[slot]
	switch {
	case s.failedCall != 0:
		c.pinCall(s.failedCall)
		u.Post(func() { u.FocusWidget("inspect-body") })
	case s.failedProcess != "":
		s.processID = s.failedProcess
		c.inspectTab(InspectorTabs.PROCESSES)
	case s.nameError:
		u.Announce("Session name was not saved. Use Rename to try again.")
	case s.thread.FailedPrompt() != "":
		u.Post(func() { u.FocusWidget("retry") })
	case s.activity.queued > 0:
		u.Post(func() { u.FocusWidget("send") })
	}
}
