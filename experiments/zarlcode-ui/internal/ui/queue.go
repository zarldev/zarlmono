package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

const resumeQueue = "Resume queue"

// The tray holds only selection and edit state. LiveRunner owns every queued message.
type steerTray struct {
	visible, editing, multiple, consumed *f.Property[bool]
	label, editor, submit                *f.Property[string]
	id                                   int
}

func newTray() steerTray {
	return steerTray{
		visible: f.NewProperty(false), editing: f.NewProperty(false),
		multiple: f.NewProperty(false), consumed: f.NewProperty(false),
		label: f.NewProperty(""), editor: f.NewProperty(""), submit: f.NewProperty("Send"),
	}
}

func (c *chats) syncTray() {
	s := &c.items[c.current]
	q := s.thread.Queued()
	// Queue controls can change without a transcript event. Update the open
	// summary here, not on an idle timer while a paused queue is waiting.
	changed := s.activity.queued != len(q)
	s.activity.queued = len(q)
	if changed && s.tab == InspectorTabs.REVIEW && s.filter.summary && c.inspector.visible.Get() {
		c.syncInspector()
	}
	tray := &c.tray
	tray.visible.Set(len(q) > 0)
	tray.multiple.Set(len(q) > 1)
	switch {
	case s.thread.Busy():
		tray.submit.Set("Queue")
	case len(q) > 0:
		tray.submit.Set(resumeQueue)
	default:
		tray.submit.Set("Send")
	}
	if len(q) == 0 {
		s.queueID = 0
		return
	}
	at := 0
	for i, m := range q {
		if m.ID == s.queueID {
			at = i
			break
		}
	}
	s.queueID = q[at].ID
	preview := strings.Join(strings.Fields(ansi.Strip(q[at].Message.Content)), " ")
	tray.label.Set(fmt.Sprintf("Queued %d/%d · %s", at+1, len(q), ansi.Truncate(preview, 70, "…")))
}

func (c *chats) changeQueue(edit bool) {
	s := &c.items[c.current]
	q := s.thread.Queued()
	for i, m := range q {
		if m.ID != s.queueID {
			continue
		}
		if edit {
			c.tray.id = m.ID
			c.tray.consumed.Set(false)
			c.tray.editor.Set(m.Message.Content)
			c.tray.editing.Set(true)
		} else {
			s.queueID = q[(i+1)%len(q)].ID
		}
		break
	}
	c.syncTray()
}

func (c *chats) queueBar() f.Element {
	return f.FlexRow(
		chromeText("", amber).ID("queue-count").BindText(c.tray.label).MinWidth(f.Px(0)).Grow(1),
		f.Button("View next").ID("queue-next").Small().Variant(f.Ghost).BindVisible(c.tray.multiple).WithTooltip("Preview the next message without changing queue order").OnClick(func() { c.changeQueue(false) }),
		f.Button("Edit").ID("queue-edit").Small().Variant(f.Ghost).OnClick(func() { c.changeQueue(true) }),
		f.Button("Remove").ID("queue-remove").Small().Variant(f.Ghost).OnClick(func() {
			s := &c.items[c.current]
			s.thread.RemoveQueued(s.queueID)
			c.controls()
		}),
	).BindVisible(c.tray.visible).Align(f.AlignCenter).Gap(spaceXS).Padding(spaceXS, spaceSM).Background(f.Solid(raised)).NoShrink()
}

func (c *chats) queueDialog() f.Element {
	return f.Dialog(
		f.Textarea().ID("queued-draft").AccessibleName("Queued message").Fluid().Height(f.TextPx(110)).BindValue(c.tray.editor),
		chromeText("This message left the queue. Add your edit to the draft without sending it.", amber).ID("queue-notice").BindVisible(c.tray.consumed),
		f.FlexRow(
			f.Button("Cancel").Variant(f.Ghost).CloseTarget("edit-queue"),
			f.Button("Save").ID("queue-save").BindText(f.Computed(c.tray.consumed, func(consumed bool) string {
				if consumed {
					return "Add to draft"
				}
				return "Save"
			})).BindEnabled(f.Computed(c.tray.editor, func(text string) bool { return strings.TrimSpace(text) != "" })).OnClick(c.saveQueueEdit),
		),
	).ID("edit-queue").Title("Edit queued message").BindOpen(c.tray.editing)
}

func (c *chats) saveQueueEdit() {
	text := c.tray.editor.Get()
	if c.tray.consumed.Get() {
		c.tray.editing.Set(false)
		c.appendDraft(text)
		return
	}
	if !c.items[c.current].thread.EditQueued(c.tray.id, text) {
		// The runner may have taken the item while its editor was open.
		// Never overwrite another queued item or silently discard the edit.
		c.tray.consumed.Set(true)
		c.inspector.ui.Announce("Message no longer queued. Add your edit to the draft or cancel.")
		return
	}
	c.tray.editing.Set(false)
	c.controls()
}

func (c *chats) submit(prompt string) bool {
	t := &c.items[c.current].thread
	if t.Busy() {
		if t.Queue(prompt) == 0 {
			return false
		}
		c.controls()
		if !c.inspector.ui.ReducedMotion {
			c.cues.queueUntil = c.inspector.ui.AnimationTime + waveLength
		}
		return true
	}
	if len(t.Queued()) > 0 {
		if c.allowTurn(c.current) && t.Promote(context.Background(), c.currentLaunch()) {
			c.cues.promoted = c.startCue()
			c.refresh(true)
		}
		return false // the draft is independent of the previously accepted input
	}
	return c.start(prompt)
}
