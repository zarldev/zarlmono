package ui

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/recovery"
	"github.com/zarldev/zarlmono/zkit/db"
)

// Only the launch workspace can own a window snapshot. Switching to another
// checkout must never move the recovery file or redirect a resumed draft.
type windowRecovery struct {
	store                     *recovery.Store
	config                    string
	dialog                    *f.Property[bool]
	label, detail, action     *f.Property[string]
	loading, damaged          bool
	loaded, missing, selected int
	last, scratch             recovery.State
	due                       time.Time
}

func (c *chats) recoveryButton(u *f.UI) f.Element {
	r := &c.recovery
	r.dialog = f.NewProperty(false)
	r.label = f.NewProperty("")
	r.detail, r.action = f.NewProperty(""), f.NewProperty("")
	return f.NewButton("", f.ButtonProps{Variant: f.Ghost, Icons: f.IconSlots{Leading: lucide.ArchiveRestore}}).
		ID("window-recovery").Small().AccessibleName("Workspace recovery").
		BindText(r.label).BindEnabled(c.startPage.enabled).WithTooltip("Recovery · Remember tabs and drafts").
		OnClick(func() {
			switch {
			case r.damaged:
				r.detail.Set("The recovery file is invalid. Remove it to start fresh? Saved conversations are kept.")
				r.action.Set("Remove snapshot")
			case r.store != nil:
				r.detail.Set("Turn off recovery and remove the local snapshot? Open tabs and saved conversations are kept.")
				r.action.Set("Turn off and remove")
			default:
				r.detail.Set("Reopen tabs and pane sizes for the launch workspace. Unsent messages are stored as plain text in your private user config. Other workspaces, images and queues are excluded. Nothing is sent automatically.")
				r.action.Set("Enable recovery")
			}
			r.dialog.Set(true)
			u.Post(func() { u.FocusWidget("recovery-cancel") })
		})
}

func (c *chats) recoveryDialog(u *f.UI) f.Element {
	r := &c.recovery
	return f.Dialog(
		f.Text("").ID("recovery-description").BindText(r.detail),
		f.FlexRow(space(),
			f.Button("Cancel").ID("recovery-cancel").Variant(f.Ghost).CloseTarget("recovery-dialog"),
			f.Button("Enable recovery").ID("recovery-confirm").BindText(r.action).OnClick(func() {
				if err := c.toggleRecovery(); err != nil {
					r.detail.Set(err.Error())
					return
				}
				r.dialog.Set(false)
				u.Post(func() { u.FocusWidget("window-recovery") })
			}),
		).Gap(spaceSM),
	).ID("recovery-dialog").Title("Workspace recovery").BindOpen(r.dialog)
}

func (c *chats) toggleRecovery() error {
	r := &c.recovery
	if r.store != nil {
		if err := r.store.Forget(); err != nil {
			return errors.New("Snapshot not removed. Check your config directory permissions.")
		}
		r.store.Close()
		r.store, r.damaged = nil, false
		r.last, r.scratch, r.due = recovery.State{}, recovery.State{}, time.Time{}
		r.label.Set("")
		c.startPage.notice.Set("Recovery off · local snapshot removed")
		return nil
	}
	root := c.workspaces.base.Root
	store, err := recovery.Open(r.config, root)
	if err != nil {
		return errors.New("Recovery unavailable. Check config permissions or close the other workspace window.")
	}
	if recovery.Exists(r.config, root) {
		store.Close()
		return errors.New("A snapshot already exists. Reopen this workspace to restore it first.")
	}
	r.store = store
	if err := c.saveBeforeQuit(); err != nil {
		store.Close()
		r.store = nil
		return err
	}
	r.label.Set("Recovery on")
	c.startPage.notice.Set("Tabs and text drafts saved for the launch workspace")
	return nil
}

func (c *chats) initRecovery(u *f.UI) {
	r := &c.recovery
	dir, err := os.UserConfigDir()
	if c.launch.Store == nil || err != nil {
		w, _ := u.Lookup("window-recovery")
		w.Hidden = true
		return
	}
	r.config = dir
	if !recovery.Exists(dir, c.launch.Root) {
		return
	}
	r.store, err = recovery.Open(dir, c.launch.Root)
	if err != nil {
		r.label.Set("Recovery busy")
		c.startPage.notice.Set("Recovery unavailable · another window may be using this workspace")
		return
	}
	r.last, err = r.store.Read()
	if err != nil {
		r.damaged = true
		r.label.Set("Check recovery")
		c.startPage.notice.Set("Recovery snapshot unreadable · left untouched")
		return
	}
	r.label.Set("Recovery on")
	state := r.last
	c.sidebarPreferred, c.inspectorPreferred, c.expandedPreferred = state.Sidebar, state.Inspector, state.Expanded
	if len(state.Tabs) == 0 {
		return
	}
	// Reuse the picker's one cancellable resume worker. No command, terminal,
	// process, queued prompt or preview is started as part of reconstruction.
	r.loading = true
	c.startPage.enabled.Set(false)
	if !c.startPage.shown.Get() {
		c.welcome(u, true)
	}
	c.nextRecovered(u)
}

func (c *chats) nextRecovered(u *f.UI) {
	r := &c.recovery
	p := &c.startPage
	for r.loaded < len(r.last.Tabs) {
		tab := r.last.Tabs[r.loaded]
		if tab.ID != "" {
			p.notice.Set(fmt.Sprintf("Restoring tab %d of %d…", r.loaded+1, len(r.last.Tabs)))
			c.resume(db.SessionRecord{ID: tab.ID, Label: tab.Name})
			return
		}
		c.recoverTab(u, conversation{}, false)
	}
	r.loading = false
	p.enabled.Set(true)
	c.selectTab(u, r.selected)
	c.list.Reveal(r.last.Active)
	c.welcome(u, false)
	if r.missing != 0 {
		c.status.Set(fmt.Sprintf("%d histories unavailable · restored as draft-only tabs", r.missing))
	}
}

func (c *chats) acceptRecovered(u *f.UI, res resumeResult) {
	c.recoverTab(u, res.conversation, res.err != nil)
	c.nextRecovered(u)
}

func (c *chats) recoverTab(u *f.UI, item conversation, unavailable bool) {
	r := &c.recovery
	tab := r.last.Tabs[r.loaded]
	if unavailable {
		r.missing++
		item = conversation{title: "Recovered draft · history unavailable", named: true, missingRecord: tab.ID}
	} else if tab.Name != "" {
		item.title, item.named = recentTitle(db.SessionRecord{Label: tab.Name}), true
	} else {
		item.title = "New session"
	}
	item.binding = workspaceBinding{root: c.workspaces.base.Root, readOnly: c.workspaces.base.ReadOnly}
	item.draft = tab.Draft
	first := r.loaded == 0
	slot := c.insertTab(item, first)
	if first {
		c.selectTab(u, slot)
		c.items[0] = conversation{}
	}
	if r.loaded == r.last.Active {
		r.selected = slot
	}
	r.loaded++
}

func (c *chats) restorable(slot int) bool {
	b := c.items[slot].binding
	base := c.workspaces.base
	return b.root == base.Root && !b.removed && b.managed.Root == "" && b.readOnly == base.ReadOnly
}

func (c *chats) restoresDrafts() bool {
	r := &c.recovery
	if r.store == nil || r.damaged || r.loading {
		return false
	}
	for _, slot := range c.open {
		if !c.restorable(slot) && c.tabDraft(slot) != "" {
			return false
		}
	}
	return true
}

func (c *chats) tabDraft(slot int) string {
	if slot == c.current {
		return c.draft.Get()
	}
	return c.items[slot].draft
}

func (c *chats) recoveryState() recovery.State {
	r := &c.recovery
	state := recovery.State{Tabs: r.scratch.Tabs[:0], Sidebar: c.sidebarPreferred, Inspector: c.inspectorPreferred, Expanded: c.expandedPreferred}
	for _, slot := range c.open {
		if !c.restorable(slot) {
			continue
		}
		if slot == c.current {
			state.Active = len(state.Tabs)
		}
		s := &c.items[slot]
		tab := recovery.Tab{ID: s.recordID(), Draft: c.tabDraft(slot)}
		if s.missingRecord != "" && tab.ID == "" && s.thread.Len() == 0 && c.openSlot(s.missingRecord) < 0 {
			tab.ID = s.missingRecord
		} else if s.named || tab.ID != "" {
			tab.Name = s.title
		}
		state.Tabs = append(state.Tabs, tab)
	}
	r.scratch = state
	return state
}

func (c *chats) pollRecovery() bool {
	r := &c.recovery
	if r.store == nil || r.loading || r.damaged {
		return false
	}
	state := c.recoveryState()
	if state.Sidebar == r.last.Sidebar && state.Inspector == r.last.Inspector && state.Expanded == r.last.Expanded && state.Active == r.last.Active && slices.Equal(state.Tabs, r.last.Tabs) {
		r.due = time.Time{}
		return false
	}
	if r.due.IsZero() {
		r.due = time.Now().Add(500 * time.Millisecond)
		return false
	}
	if time.Now().Before(r.due) {
		return false
	}
	if err := c.saveBeforeQuit(); err != nil {
		c.status.Set(err.Error())
		r.label.Set("Not saved")
		r.due = time.Now().Add(30 * time.Second)
	}
	return true
}

func (c *chats) saveBeforeQuit() error {
	r := &c.recovery
	if r.store == nil || r.loading || r.damaged {
		return nil
	}
	state := c.recoveryState()
	if err := r.store.Save(state); err != nil {
		return errors.New("Window not saved · check storage, 32-tab or 2 MiB recovery limits")
	}
	r.last, r.scratch = state, r.last
	r.label.Set("Recovery on")
	r.due = time.Time{}
	return nil
}

func (c *chats) closeRecovery() {
	if store := c.recovery.store; store != nil {
		_ = c.saveBeforeQuit()
		store.Close()
		c.recovery.store = nil
	}
}
