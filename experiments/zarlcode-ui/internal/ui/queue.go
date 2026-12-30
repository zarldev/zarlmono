package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// The tray holds only selection and edit state. LiveRunner owns every queued message.
type steerTray struct {
	visible, editing      *f.Property[bool]
	label, editor, submit *f.Property[string]
	id                    int
}

func newTray() steerTray {
	return steerTray{visible: f.NewProperty(false), editing: f.NewProperty(false), label: f.NewProperty(""), editor: f.NewProperty(""), submit: f.NewProperty("Send")}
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
	switch {
	case s.thread.Busy():
		tray.submit.Set("Queue")
	case len(q) > 0:
		tray.submit.Set("Resume")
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
		f.Button("Next").ID("queue-next").Small().Variant(f.Ghost).OnClick(func() { c.changeQueue(false) }),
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
		f.Textarea().ID("queued-draft").Fluid().Height(f.Px(110)).BindValue(c.tray.editor),
		f.FlexRow(
			f.Button("Cancel").Variant(f.Ghost).CloseTarget("edit-queue"),
			f.Button("Save").ID("queue-save").OnClick(func() {
				if strings.TrimSpace(c.tray.editor.Get()) == "" {
					return
				}
				ok := c.items[c.current].thread.EditQueued(c.tray.id, c.tray.editor.Get())
				c.tray.editing.Set(false)
				c.controls()
				if !ok {
					c.status.Set("queued input already consumed")
				}
			}),
		),
	).ID("edit-queue").Title("edit queued message").BindOpen(c.tray.editing)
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
