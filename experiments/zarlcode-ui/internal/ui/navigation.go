package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
)

func (c *chats) showSidebar(open bool) {
	open = open && !(c.inspector.wide && c.inspector.visible.Get())
	c.sidebar.Set(open)
	c.layoutDividers()
	c.reflow()
}

func (c *chats) toggleSidebar(u *f.UI) {
	open := !c.sidebar.Get()
	if open && !c.inspector.showChat.Get() {
		c.showInspector(false)
	}
	if open && c.inspector.wide && c.inspector.visible.Get() {
		c.expandInspector() // Return to the shared layout before revealing sessions.
	}
	if !c.compact {
		c.wideHidden = !open
	}
	if !open && (u.Focused() == "sessions" || u.Focused() == "sidebar-divider") {
		u.FocusWidget("draft")
	}
	c.showSidebar(open)
}

func (c *chats) newSession(u *f.UI) {
	if c.needsWorkspaceChoice() {
		c.openWorkspaces(u)
		return
	}
	c.addConversation(u, c.items[c.current].binding, "")
}

func (c *chats) addConversation(u *f.UI, binding workspaceBinding, draft string) {
	c.appendTab(u, conversation{title: "New session", binding: binding, draft: draft}, false)
	u.Post(func() { u.FocusWidget("draft") })
}

func (c *chats) choose(u *f.UI, index int) {
	c.selectTab(u, index)
	if c.compact {
		c.showSidebar(false)
	}
}

func (c *chats) sessionList(u *f.UI) f.Element {
	c.reordering = f.NewProperty(false)
	reorder := f.NewToggle("Reorder sessions", f.ToggleProps{
		Variant: f.Ghost, IconOnly: true, Icons: f.IconSlots{Leading: lucide.ArrowUpDown},
		OnChange: func(on bool) { c.setReordering(u, on) },
	}).ID("reorder-sessions").BindChecked(c.reordering).Small().Size(compactActionSize, compactActionSize).NoShrink().
		WithTooltip("Reorder sessions · Drag rows or use ↑/↓ · Esc to finish")
	return f.FlexColumn(
		f.FlexRow(
			chromeHeading("Sessions"),
			chromeText("", muted).FontSize(metaSize).ID("session-count").BindText(c.sessionCount), space(),
			reorder,
			iconAction("rename-session", c.commandHint("session.rename", "Rename selected session"), lucide.Pencil, func() { c.startRename(u) }).Size(compactActionSize, compactActionSize),
			iconAction("close-session", c.commandHint("session.close", "Close selected session"), lucide.Trash, func() { c.requestClose(u) }).Size(compactActionSize, compactActionSize),
		).Gap(spaceXS).Align(f.AlignCenter).Padding(spaceXS),
		f.NewVirtualList(f.VirtualListOptions{
			Count: 1, RowHeight: 56, AccessibleLabel: func(i int) string {
				item := &c.items[c.open[i]]
				name := item.title
				if item.thread.Busy() || item.thread.FailedPrompt() != "" {
					name += ", " + item.thread.Status()
				} else if item.unread {
					name += ", completed"
				}
				if item.failedProcess != "" {
					name += ", process failed"
				} else if item.needsAttention() {
					name += ", needs attention"
				}
				if item.thread.Busy() && item.activity.waiting && item.thread.Status() == "running" {
					name += ", waiting for provider"
				}
				if work := item.activity.summary(); work != "" {
					name += ", " + work
				}
				if item.binding.requiresGit() || item.binding.root != c.workspaces.base.Root {
					name += ", " + item.binding.label()
				}
				if target := item.thread.ModelLabel(""); target != "" {
					name += ", " + target
				}
				return name
			},
			OnSelect: func(i int) {
				if i >= 0 {
					c.switchTo(u, c.open[i])
				}
			},
			OnKey: func(i int, key f.Key, _ f.Modifiers) bool {
				if !c.reordering.Get() {
					return false
				}
				switch key {
				case f.KeyEscape:
					c.setReordering(u, false)
				case f.KeyUp:
					c.moveSession(u, i, i-1)
				case f.KeyDown:
					c.moveSession(u, i, i+1)
				default:
					return false
				}
				return true
			},
			Paint: c.paintSession,
		}).ID("sessions").Into(&c.list).Grow(1).Basis(f.Px(0)),
	).ID("sidebar").Padding(spaceSM).Gap(spaceSM).Width(f.Px(float64(c.sidebarWidth()))).NoShrink().Background(f.Solid(raised))
}

func (c *chats) paintSession(r *f.Renderer, i int, b f.Rect, s f.VirtualRowState) {
	item := &c.items[c.open[i]]
	state, shade := item.sessionState(c.open[i] != c.current && item.draft != "")
	if state == "Open" && item.thread.Len() > 0 {
		state = fmt.Sprintf("%d messages", item.thread.Len())
	}
	// A pending default is not the model that produced a restored conversation.
	// Show only an attached runner's target, with workspace identity first.
	model := item.thread.ModelLabel("")
	if _, name, ok := strings.Cut(model, " / "); ok {
		model = name
	}
	detail := model
	if item.binding.requiresGit() || item.binding.root != c.workspaces.base.Root {
		root := item.binding.root
		if item.binding.managed.Root != "" {
			root = item.binding.managed.Source
		}
		detail = workspaceName(root, item.binding.branch)
		if model != "" {
			detail += " · " + model
		}
	}
	if work := item.activity.summary(); work != "" {
		if detail != "" {
			work += " · " + detail
		}
		detail = work
	}
	if item.unread && !s.Hovered && !c.inspector.ui.ReducedMotion {
		if tint := motionTint(raised, shade, item.settledAt, time.Now()); tint != raised {
			box := b
			box.H -= spaceXS
			r.Fill(box, spaceXS, tint)
		}
	}
	if c.reordering.Get() {
		c.paintSessionGrip(r, i, b)
		b.X += spaceLG
		b.W -= spaceLG
	}
	paintStatusRow(r, b, s, c.open[i] == c.current, item.title, state, detail, shade)
}

func (c *chats) commands(u *f.UI) { c.openCommands(u, false) }

func (c *chats) openCommands(u *f.UI, slashOnly bool) {
	c.commandMenu(u, slashOnly, "")
}

// Complete a slash prefix on explicit Tab, never while typing a path or prose.
// Keep it in the composer until selection so Escape needs no draft restoration.
func (c *chats) completeSlash(u *f.UI) bool {
	prefix := c.draft.Get()
	if !strings.HasPrefix(prefix, "/") {
		return false
	}
	for _, action := range c.actions {
		if action.ID != paletteCommand && strings.HasPrefix(action.Slash, prefix) {
			c.commandMenu(u, true, prefix)
			return true
		}
	}
	return false
}

func (c *chats) commandMenu(u *f.UI, slashOnly bool, prefix string) {
	var items []f.CommandItem
	for _, descriptor := range c.orderedCommands() {
		if descriptor.ID == paletteCommand || slashOnly && (descriptor.Slash == "" || !strings.HasPrefix(descriptor.Slash, prefix)) {
			continue
		}
		title := descriptor.Title
		if slashOnly {
			title = descriptor.Slash + "  ·  " + title
		}
		items = append(items, f.CommandItem{ID: "command:" + string(descriptor.ID), Text: title, Shortcut: descriptor.Shortcut, Keywords: []string{descriptor.Slash}})
	}
	if slashOnly {
		for _, profile := range c.inspector.inventory.profiles {
			slash := c.skillSlash(profile)
			if slash != "" && strings.HasPrefix(slash, prefix) {
				items = append(items, f.CommandItem{ID: "skill:" + slash, Text: slash + "  ·  " + profile.Description})
			}
		}
	} else {
		for row, i := range c.open {
			items = append(items, f.CommandItem{ID: "session:" + strconv.Itoa(i), Text: fmt.Sprintf("%02d  /  %s", row+1, c.items[i].title)})
		}
	}
	if err := u.SetCommandItems("actions", items); err != nil {
		c.status.Set("commands unavailable")
		return
	}
	if err := u.SetCommandQuery("actions", ""); err != nil {
		c.status.Set("search unavailable")
		return
	}
	c.slashSeed = prefix
	c.palette.Set(true)
	u.Post(func() { u.FocusWidget("actions::input") })
}

func (c *chats) commandDialog(u *f.UI) f.Element {
	menu := f.NewCommand(f.CommandProps{
		Options: f.CommandOptions{Placeholder: "Find a session or command…", EmptyText: "No matches", Loop: true},
		OnSelect: func(choice f.CommandSelection) {
			c.palette.Set(false)
			if slash, ok := strings.CutPrefix(choice.ID, "skill:"); ok {
				if c.draft.Get() == c.slashSeed {
					c.profileCommand(u, slash)
				}
				c.slashSeed = ""
				return
			}
			if id, ok := strings.CutPrefix(choice.ID, "command:"); ok {
				if c.slashSeed != "" && c.draft.Get() == c.slashSeed {
					u.Blur()
					c.draft.Set("")
				}
				c.slashSeed = ""
				c.runCommand(u, command.ID(id))
				return
			}
			if raw, ok := strings.CutPrefix(choice.ID, "session:"); ok {
				index, err := strconv.Atoi(raw)
				if err == nil && index >= 0 && index < len(c.items) {
					c.choose(u, index)
				}
			}
		},
	}).ID("actions").Height(f.Px(295))
	return f.Dialog(menu).ID("palette").Title("sessions  /  commands").BindOpen(c.palette)
}
