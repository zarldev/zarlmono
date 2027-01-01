package ui

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// The dialog targets an open slot, never a position in a filtered list.
type renameSession struct {
	shown        *f.Property[bool]
	name, notice *f.Property[string]
	slot         int
}

func (c *chats) renameDialog(u *f.UI) f.Element {
	r := &c.rename
	r.shown = f.NewProperty(false)
	r.name, r.notice = f.NewProperty(""), f.NewProperty("")
	return f.Dialog(
		f.Input().ID("session-name").AccessibleName("Session name").Placeholder("Session name").BindValue(r.name).Fluid(),
		chromeText("", muted).ID("rename-notice").BindText(r.notice).FontSize(metaSize),
		f.FlexRow(space(),
			f.Button("Cancel").ID("rename-cancel").Variant(f.Ghost).CloseTarget("rename-dialog"),
			f.Button("Rename").ID("rename-save").OnClick(func() { c.applyRename(u) }),
		).Align(f.AlignCenter).Gap(spaceSM),
	).ID("rename-dialog").Title("Rename session").BindOpen(r.shown)
}

const nameCommand = "/name"

// A name argument is local metadata, never text for the provider. Leave
// unrelated slash prefixes and absolute paths to the normal message path.
func (c *chats) nameSession(u *f.UI, text string) bool {
	suffix, ok := strings.CutPrefix(text, nameCommand)
	if !ok || suffix == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(suffix)
	if !unicode.IsSpace(first) {
		return false
	}
	u.Blur()
	c.draft.Set("")
	c.rename.slot = c.current
	c.rename.name.Set(strings.TrimSpace(suffix))
	if !c.applyRename(u) {
		c.rename.shown.Set(true)
		u.Post(func() { u.FocusWidget("session-name") })
	}
	return true
}

func (c *chats) startRename(u *f.UI) { c.renameSlot(u, c.current) }

func (c *chats) renameSlot(u *f.UI, slot int) {
	r := &c.rename
	s := &c.items[slot]
	u.Blur()
	r.slot = slot
	r.name.Set(s.title)
	r.notice.Set("Choose a name up to 72 characters.")
	if s.thread.Busy() {
		r.notice.Set("The name will be saved after this turn.")
	}
	r.shown.Set(true)
	u.Post(func() {
		u.FocusWidget("session-name")
		if err := u.SetSelection("session-name", 0, utf8.RuneCountInString(r.name.Get())); err != nil {
			u.Announce("Edit session name")
		}
	})
}

func (c *chats) applyRename(u *f.UI) bool {
	r := &c.rename
	name := strings.Join(strings.Fields(r.name.Get()), " ")
	if name == "" || utf8.RuneCountInString(name) > 72 || strings.IndexFunc(name, func(v rune) bool { return unicode.IsControl(v) || unicode.Is(unicode.Bidi_Control, v) }) >= 0 {
		r.notice.Set("Enter a name with 1–72 visible characters.")
		return false
	}
	s := &c.items[r.slot]
	if !s.thread.Busy() && !c.saveName(r.slot, name) {
		r.notice.Set("Name not saved. Check for changes in another window.")
		return false
	}
	s.pendingName = s.thread.Busy()
	s.named = true
	s.title = name
	s.nameError = false
	r.shown.Set(false)
	c.controls()
	if c.startPage.shown.Get() {
		c.refreshPicker()
		u.Post(func() { u.FocusWidget("session-search") })
	} else {
		u.Post(func() { u.FocusWidget("draft") })
	}
	if s.pendingName {
		u.Announce("Renamed. Saving after this turn.")
	} else {
		u.Announce("Session renamed")
	}
	return true
}

func (c *chats) saveName(slot int, name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer cancel()
	return c.items[slot].thread.Rename(ctx, c.launchFor(slot), name) == nil
}

// Only the UI updates the title while the runner owns its in-flight save.
// Apply queued label edits before admitting a follow-up on this same thread.
func (c *chats) finishRename(slot int) {
	s := &c.items[slot]
	s.pendingName = false
	s.nameError = !c.saveName(slot, s.title)
	if s.nameError {
		c.inspector.ui.Announce("Session name not saved. Rename again to retry.")
	}
}

func (s *conversation) titleFromPrompt(prompt string) {
	if !s.named {
		s.title = strings.Join(strings.Fields(prompt), " ")
	}
}
