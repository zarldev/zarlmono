package ui

import (
	"slices"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
)

const (
	suggestionsID  = "slash-suggestions"
	suggestionRows = 4
)

// slashSuggestions belongs to the view thread. A dismissal lasts until the
// draft changes or another session becomes current.
type slashSuggestions struct {
	inventoryChanged bool
	draft            string
	session          int
	dismissed        bool
	shown            *f.Property[bool]
	list             *f.VirtualList
	matches          []command.Descriptor
}

func (c *chats) suggestionView(u *f.UI) f.Element {
	s := &c.slashSuggestions
	s.shown = f.NewProperty(false)
	return f.NewVirtualList(f.VirtualListOptions{
		RowHeight:  rowHeightCompact,
		FontFamily: f.MonospaceFont,
		AccessibleLabel: func(i int) string {
			return suggestionLabel(s.matches[i])
		},
		Paint: func(r *f.Renderer, i int, b f.Rect, state f.VirtualRowState) {
			switch {
			case state.Selected:
				r.Fill(b, 3, selection)
			case state.Hovered:
				r.Fill(b, 3, graphite)
			}
			b.X += spaceSM
			b.W -= spaceSM
			paintToolLabel(r, b, suggestionLabel(s.matches[i]))
		},
		OnPress: func(i int, _, _ float64) bool {
			return c.chooseSuggestion(u, i)
		},
		OnActivate: func(i int) { c.chooseSuggestion(u, i) },
	}).ID(suggestionsID).AccessibleName("Slash command suggestions").Into(&s.list).
		BindVisible(s.shown).Height(f.Px(rowHeightCompact)).NoShrink().Background(f.Solid(raised))
}

func suggestionLabel(item command.Descriptor) string {
	label := item.Slash + "  ·  " + item.Title
	if item.Shortcut != "" {
		label += "  ·  " + item.Shortcut
	}
	return label
}

func (c *chats) syncSuggestions(u *f.UI) bool {
	s := &c.slashSuggestions
	draft := c.draft.Get()
	changed := draft != s.draft || c.current != s.session
	if changed || s.inventoryChanged {
		if changed {
			s.draft, s.session, s.dismissed = draft, c.current, false
		}
		s.inventoryChanged = false
		s.matches = s.matches[:0]
		if strings.HasPrefix(draft, "/") {
			for _, item := range c.orderedCommands() {
				if strings.HasPrefix(item.Slash, draft) && slices.ContainsFunc(c.actions, func(action workbenchAction) bool {
					return action.ID == item.ID && action.Slash == item.Slash
				}) {
					s.matches = append(s.matches, item)
				}
			}
		}
		s.matches = append(s.matches, c.profileSuggestions(draft)...)
		s.list.SetCount(len(s.matches))
		if len(s.matches) > 0 {
			selected := slices.IndexFunc(s.matches, func(item command.Descriptor) bool { return item.Slash == draft })
			s.list.Select(max(0, selected))
			s.list.Reveal(max(0, selected))
		}
	}
	focused := u.Focused()
	show := !s.dismissed && len(s.matches) > 0 && (focused == "draft" || focused == suggestionsID) &&
		!c.modelPicker.shown.Get() && !c.palette.Get() && !c.settings.shown.Get() && !c.startPage.shown.Get() && !c.tray.editing.Get() &&
		c.inspector.showChat.Get() && !u.Visible("vault-confirm")
	visibilityChanged := show != s.shown.Get()
	if visibilityChanged {
		s.shown.Set(show)
		if show && focused == "draft" {
			u.Announce("Slash command suggestions. Use Up and Down to select, Enter to run, or Escape to dismiss.")
		}
	}
	if !show {
		return visibilityChanged
	}
	height := f.Px(float64(min(len(s.matches), suggestionRows)*rowHeightCompact) * u.TextScale())
	if s.list.Root().Flex.Height != height {
		s.list.Root().Flex.Height = height
		return true
	}
	return changed || visibilityChanged
}

// For named arguments Tab completes the selected value without executing it.
// Command names still use the searchable palette. Modified Enter stays with Send.
func (c *chats) suggestionKey(u *f.UI, k f.Key, mod f.Modifiers) bool {
	if k == f.KeyTab && mod == (f.Modifiers{}) && u.Focused() == "draft" {
		c.syncSuggestions(u)
		s := &c.slashSuggestions
		if !s.shown.Get() {
			return false
		}
		choice := s.matches[max(0, s.list.Selected())]
		if strings.HasPrefix(string(choice.ID), "profile.") {
			text := choice.Slash
			u.Blur()
			c.draft.Set(text)
			c.focusDraftEnd(u)
			return true
		}
	}
	if k != f.KeyEscape && (mod != (f.Modifiers{}) || k != f.KeyUp && k != f.KeyDown && k != f.KeyEnter) {
		return false
	}
	c.syncSuggestions(u)
	s := &c.slashSuggestions
	if !s.shown.Get() {
		return false
	}
	switch k {
	case f.KeyEscape:
		s.dismissed = true
		s.shown.Set(false)
		if u.Focused() == suggestionsID {
			u.FocusWidget("draft")
		}
	case f.KeyUp, f.KeyDown:
		index := s.list.Selected()
		next := 0
		if index >= 0 {
			delta := 1
			if k == f.KeyUp {
				delta = -1
			}
			next = (index + delta + len(s.matches)) % len(s.matches)
		}
		s.list.Select(next)
		s.list.Reveal(next)
		if next != index {
			u.Announce(suggestionLabel(s.matches[next]))
		}
	case f.KeyEnter:
		return c.chooseSuggestion(u, max(0, s.list.Selected()))
	}
	return true
}

func (c *chats) chooseSuggestion(u *f.UI, i int) bool {
	s := &c.slashSuggestions
	// A pointer or accessibility action must not apply an obsolete result.
	if !s.shown.Get() || c.current != s.session || c.draft.Get() != s.draft || i < 0 || i >= len(s.matches) {
		return false
	}
	s.shown.Set(false)
	used := c.slashCommand(u, s.matches[i].Slash)
	// Restore after the bound textarea has picked up the cleared draft. Actions
	// that open another surface or already moved focus own that focus.
	u.Post(func() {
		if !c.palette.Get() && !c.settings.shown.Get() && !c.startPage.shown.Get() && c.inspector.showChat.Get() && u.Focused() == "" {
			u.FocusWidget("draft")
		}
	})
	return used
}
