package ui

import (
	"context"
	"errors"
	"strconv"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
)

const modelPickerMenu = "model-choices"

// The picker owns one preparation at a time, including after dismissal until
// the worker drains. The conversation index is resolved only on the UI thread.
type modelPicker struct {
	shown, search, settings *f.Property[bool]
	notice                  *f.Property[string]
	choices                 []prefs.ModelSelection
	origin                  int
	pending                 *session.ModelSwitch
}

func (c *chats) modelPickerView(u *f.UI) f.Element {
	p := &c.modelPicker
	p.shown, p.search, p.settings = f.NewProperty(false), f.NewProperty(false), f.NewProperty(false)
	p.notice = f.NewProperty("")
	menu := f.NewCommand(f.CommandProps{
		Options: f.CommandOptions{Placeholder: "Search providers and models…", EmptyText: "No matching models", Loop: true},
		OnSelect: func(choice f.CommandSelection) {
			i, err := strconv.Atoi(choice.ID)
			if err == nil && i >= 0 && i < len(p.choices) {
				c.chooseModel(u, p.choices[i])
			}
		},
	}).ID(modelPickerMenu).Height(f.Px(282)).BindVisible(p.search)
	return f.Dialog(
		f.Text("").Color(muted).ID("model-picker-status").BindText(p.notice).MinWidth(f.Px(0)), menu,
		f.FlexRow(
			f.Button("Model settings").ID("model-settings").Variant(f.Ghost).BindVisible(p.settings).OnClick(func() {
				p.shown.Set(false)
				u.Post(func() {
					c.settings.section.Set("models & routing")
					c.settings.query.Set("")
					c.showSettings(u)
				})
			}), space(),
			f.Button("Close").ID("model-close").Variant(f.Outline).CloseTarget("model-picker"),
		),
	).ID("model-picker").Title("Switch model").
		Description("Only affects this open conversation. History is kept and settings are unchanged. Provider access is not verified here.").
		BindOpen(p.shown).OnOpenChange(func(open bool) {
		if !open && p.pending != nil {
			p.pending.Cancel()
		}
	})
}

func (c *chats) openModelPicker(u *f.UI) {
	p := &c.modelPicker
	if p.shown.Get() || c.settings.shown.Get() || c.startPage.shown.Get() || c.palette.Get() || c.tray.editing.Get() {
		return
	}
	if p.pending != nil {
		u.Announce("Wait for the previous model switch to finish.")
		return
	}
	p.origin = c.current
	p.search.Set(false)
	p.settings.Set(c.launch.Store != nil)
	p.choices = nil
	p.shown.Set(true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	active, choices, err := c.items[c.current].thread.ModelChoices(ctx)
	if err != nil {
		p.notice.Set(modelSwitchHint(err))
		u.Post(func() { u.FocusWidget("model-close") })
		return
	}
	items := make([]f.CommandItem, 0, len(choices))
	for i, selection := range choices {
		text := selection.Provider + " / " + selection.Model
		if selection.Model == "" {
			text = selection.Provider + " / provider default"
		}
		if selection == active {
			text += " (active)"
		}
		items = append(items, f.CommandItem{ID: strconv.Itoa(i), Text: text, Disabled: selection == active})
	}
	if err := u.SetCommandItems(modelPickerMenu, items); err != nil {
		p.notice.Set("Model choices are unavailable. Close the picker and try again.")
		return
	}
	if err := u.SetCommandQuery(modelPickerMenu, ""); err != nil {
		p.notice.Set("Model search is unavailable. Close the picker and try again.")
		return
	}
	p.choices = choices
	p.search.Set(true)
	p.notice.Set("Active: " + c.activeModel.Get())
	u.Post(func() { u.FocusWidget(modelPickerMenu + "::input") })
}

func (c *chats) chooseModel(u *f.UI, selection prefs.ModelSelection) {
	p := &c.modelPicker
	if !p.shown.Get() || p.pending != nil || p.origin != c.current {
		return
	}
	op, err := c.items[p.origin].thread.BeginModelSwitch(context.Background(), selection)
	if err != nil {
		p.notice.Set(modelSwitchHint(err))
		return
	}
	p.pending = op
	p.search.Set(false)
	p.settings.Set(false)
	p.notice.Set("Preparing the selected model…")
	u.Announce(p.notice.Get())
}

// Let the modal keep its text and navigation keys; do not let Escape stop a
// turn behind it. FluidUI also dismisses the dialog on an outside click.
func (c *chats) modelKey(_ *f.UI, k f.Key, _ f.Modifiers) bool {
	p := &c.modelPicker
	if !p.shown.Get() || k != f.KeyEscape {
		return false
	}
	if p.pending != nil {
		p.pending.Cancel()
	}
	p.shown.Set(false)
	return true
}

func (c *chats) pollModel(u *f.UI) bool {
	p := &c.modelPicker
	if p.pending == nil {
		return false
	}
	if !p.shown.Get() || p.origin != c.current {
		p.pending.Cancel()
	}
	done, err := c.items[p.origin].thread.FinishModelSwitch(p.pending)
	if !done {
		return false
	}
	p.pending = nil
	if err != nil {
		if p.shown.Get() {
			p.notice.Set(modelSwitchHint(err))
			p.search.Set(true)
			p.settings.Set(c.launch.Store != nil)
			u.Announce(p.notice.Get())
			u.Post(func() { u.FocusWidget(modelPickerMenu + "::input") })
		}
		return true
	}
	p.shown.Set(false)
	c.syncModel()
	if p.origin == c.current {
		c.cues.model = c.startCue()
	}
	u.Announce("This conversation now uses " + c.activeModel.Get() + ". History and defaults are unchanged.")
	return true
}

func (c *chats) modelPending() bool { return c.modelPicker.pending != nil }

func (p *modelPicker) close() {
	if p.pending != nil {
		p.pending.Close()
		p.pending = nil
	}
}

func modelSwitchHint(err error) string {
	switch {
	case errors.Is(err, session.ErrModelNotReady):
		return "Switch after the first turn opens this conversation. To change the starting model for new conversations, use Model settings."
	case errors.Is(err, engine.ErrRuntimeBusy):
		return "Wait for this conversation’s turn, queued input, and background work to finish. Then reopen the picker to switch."
	case errors.Is(err, rewind.ErrTarget):
		return "The selected model cannot continue this history. The active model is unchanged. Use a new conversation for that model."
	case errors.Is(err, context.DeadlineExceeded):
		return "Model setup timed out. The active model is unchanged."
	default:
		return "The active model is unchanged. Check the provider configuration and credentials in Settings, then try again."
	}
}
