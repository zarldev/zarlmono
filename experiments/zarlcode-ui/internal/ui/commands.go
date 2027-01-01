package ui

import (
	"cmp"
	"fmt"
	"slices"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/config"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/extensions"
)

const (
	workbenchContext = "workbench"
	paletteCommand   = command.ID("app.commands")
)

type workbenchAction struct {
	command.Descriptor
	run func(*chats, *f.UI)
}

func workbenchActions() []workbenchAction {
	return []workbenchAction{
		{command.Descriptor{ID: "draft.image", Slash: "/attach", Title: "Attach images to draft", Shortcut: "Ctrl+Shift+U"}, func(c *chats, u *f.UI) { u.Post(func() { c.chooseImages(u) }) }},
		{command.Descriptor{ID: "draft.paste-image", Slash: "/paste-image", Title: "Paste image from clipboard"}, func(c *chats, u *f.UI) { u.Post(func() { c.pasteImage(u) }) }},
		{command.Descriptor{ID: "session.rename", Slash: nameCommand, Title: "Rename session", Shortcut: "F2"}, (*chats).startRename},
		{command.Descriptor{ID: "session.new", Slash: "/new", Title: "New session", Shortcut: "Ctrl+N"}, (*chats).newSession},
		{command.Descriptor{ID: "session.close", Slash: "/close", Title: "Close selected session", Shortcut: "Ctrl+W"}, (*chats).requestClose},
		{command.Descriptor{ID: "session.worktree", Slash: "/worktree", Title: "Choose workspace or create isolated worktree", Shortcut: "Ctrl+Shift+I"}, func(c *chats, u *f.UI) { u.Post(func() { c.openWorkspaces(u) }) }},
		{command.Descriptor{ID: "session.recent", Slash: "/recent", Title: "Switch or resume sessions", Shortcut: "Ctrl+O"}, func(c *chats, u *f.UI) { c.welcome(u, true) }},
		{command.Descriptor{ID: "app.settings", Slash: "/settings", Title: "Settings", Shortcut: "Ctrl+,", FixedShortcut: true}, func(c *chats, u *f.UI) { u.Post(func() { c.showSettings(u) }) }},
		{command.Descriptor{ID: "session.model", Slash: "/model", Title: "Switch conversation model", Shortcut: "Ctrl+Shift+M"}, func(c *chats, u *f.UI) { u.Post(func() { c.openModelPicker(u) }) }},
		{command.Descriptor{ID: paletteCommand, Slash: "/help", Title: "Search sessions and commands", Shortcut: "Ctrl+K"}, (*chats).commands},
		{command.Descriptor{ID: "inspector.processes", Slash: "/processes", Title: "Running processes", Shortcut: "Ctrl+P"}, func(c *chats, _ *f.UI) { c.inspectTab(InspectorTabs.PROCESSES) }},
		{command.Descriptor{ID: "inspector.plan", Slash: "/plan", Title: "View plan"}, func(c *chats, _ *f.UI) { c.inspectTab(InspectorTabs.PLAN) }},
		{command.Descriptor{ID: "inspector.changes", Slash: "/changes", Title: "View changed files"}, func(c *chats, _ *f.UI) { c.inspectTab(InspectorTabs.CHANGES) }},
		{command.Descriptor{ID: "inspector.agents", Slash: "/agents", Title: "View agents"}, func(c *chats, u *f.UI) {
			c.inspectTab(InspectorTabs.AGENTS)
			u.Post(func() {
				if u.Visible("inspector-items") && c.inspector.directory.list.Count() > 0 {
					u.FocusWidget("inspector-items")
				}
			})
		}},
		{command.Descriptor{ID: "inspector.git", Slash: "/git", Title: "View Git"}, func(c *chats, _ *f.UI) { c.inspectTab(InspectorTabs.GIT) }},
		{command.Descriptor{ID: "draft.skill", Slash: "/skill", Title: "Choose a skill to preview"}, func(c *chats, u *f.UI) { c.beginProfileChoice(u, "/skill") }},
		{command.Descriptor{ID: "profile.agent", Slash: "/agent", Title: "Choose an agent profile"}, func(c *chats, u *f.UI) { c.beginProfileChoice(u, "/agent") }},
		{command.Descriptor{ID: "inspector.live", Slash: "/activity", Title: "Inspect live activity"}, func(c *chats, _ *f.UI) { c.inspectTab(InspectorTabs.LIVE) }},
		{command.Descriptor{ID: "inspector.preview", Slash: "/preview", Title: "View local preview"}, func(c *chats, _ *f.UI) { c.inspectTab(InspectorTabs.PREVIEW) }},
		{command.Descriptor{ID: "inspector.catalog", Slash: "/catalog", Title: "View catalog"}, func(c *chats, _ *f.UI) { c.openCatalog("") }},
		{command.Descriptor{ID: "inspector.skills", Slash: "/skills", Title: "Browse skills"}, func(c *chats, _ *f.UI) { c.openCatalog(capability.KindSkill) }},
		{command.Descriptor{ID: "inspector.profiles", Slash: "/profiles", Title: "Browse agent profiles"}, func(c *chats, _ *f.UI) { c.openCatalog(capability.KindAgent) }},
		{command.Descriptor{ID: "inspector.tools", Slash: "/tools", Title: "Observed tools"}, func(c *chats, _ *f.UI) { c.openCatalog(capability.KindTool) }},
		{command.Descriptor{ID: "session.usage", Slash: "/usage", Title: "Session tokens and context"}, (*chats).openUsage},
		{command.Descriptor{ID: "session.recap", Slash: "/recap", Title: "Session summary and verification"}, (*chats).openSessionSummary},
		{command.Descriptor{ID: "session.alerts", Slash: "/alerts", Title: "Toggle background attention notifications"}, (*chats).toggleAlerts},
		{command.Descriptor{ID: "inspector.review", Slash: "/review", Title: "Review changes and shell results"}, func(c *chats, _ *f.UI) { c.openReview(reviewFilter{name: "Review"}) }},
		{command.Descriptor{ID: "inspector.failures", Slash: "/failures", Title: "Inspect failed calls"}, func(c *chats, _ *f.UI) { c.openReview(reviewFilter{name: "Failures", failures: true}) }},
		{command.Descriptor{ID: "inspector.expand", Title: "Expand or restore inspector", Shortcut: "Ctrl+E"}, func(c *chats, _ *f.UI) { c.expandInspector() }},
		{command.Descriptor{ID: "inspector.toggle", Title: "Toggle inspector", Shortcut: "Ctrl+J"}, func(c *chats, _ *f.UI) { c.showInspector(!c.inspector.visible.Get()) }},
		{command.Descriptor{ID: "sidebar.toggle", Title: "Toggle sessions", Shortcut: "Ctrl+B"}, (*chats).toggleSidebar},
		{command.Descriptor{ID: "session.next", Title: "Next open session", Shortcut: "Ctrl+."}, func(c *chats, u *f.UI) { c.cycleSession(u, 1, false) }},
		{command.Descriptor{ID: "session.previous", Title: "Previous open session", Shortcut: "Ctrl+Shift+."}, func(c *chats, u *f.UI) { c.cycleSession(u, -1, false) }},
		{command.Descriptor{ID: "session.attention", Title: "Next session needing attention", Shortcut: "Ctrl+Shift+J"}, func(c *chats, u *f.UI) { c.cycleSession(u, 1, true) }},
		{command.Descriptor{ID: "inspector.next-failure", Title: "Next failed call in session", Shortcut: "Ctrl+Shift+G"}, (*chats).nextFailure},
		{command.Descriptor{ID: "inspector.back", Title: "Back to previous inspector view", Shortcut: "Ctrl+Shift+B"}, (*chats).inspectorBack},
		{command.Descriptor{ID: "draft.focus", Title: "Focus message", Shortcut: "Ctrl+L"}, (*chats).focusComposer},
	}
}

// Only exact aliases, session names and named profile requests are local. Other paths and prose
// stay in the draft submission flow. Never re-interpret a retry or queued turn.
func (c *chats) slashCommand(u *f.UI, text string) bool {
	if len(text) == 0 || text[0] != '/' {
		return false
	}
	if c.nameSession(u, text) || c.profileCommand(u, text) {
		return true
	}
	if text == "/" {
		text = "/help"
	}
	for _, action := range c.actions {
		if action.Slash != text {
			continue
		}
		u.Blur()
		c.draft.Set("")
		if action.ID == paletteCommand {
			c.openCommands(u, true)
			return true
		}
		return c.runCommand(u, action.ID)
	}
	return false
}

func (c *chats) shortcut(id command.ID) string {
	for _, item := range c.commandRegistry.Snapshot() {
		if item.ID == id {
			return item.Shortcut
		}
	}
	return ""
}

func (c *chats) commandHint(id command.ID, title string) string {
	if key := c.shortcut(id); key != "" {
		return title + " · " + key
	}
	return title
}

func (c *chats) initCommands() error {
	c.actions = workbenchActions()
	c.actions = append(c.actions, c.checksAction())
	c.addToolViews()
	var profile config.Profile
	platform := c.launch.Platform
	if platform != nil {
		persisted, err := config.LoadUserProfile(c.launch.Root)
		if err != nil {
			return err
		}
		legacy, err := command.LoadUserKeybindings()
		if err != nil {
			return err
		}
		profile = config.Merge(config.Profile{Keybindings: legacy}, persisted, platform.Config)
		prompts, err := command.LoadUserPrompts()
		if err != nil {
			return fmt.Errorf("load prompt templates: %w", err)
		}
		extras, err := extensions.Load()
		if err != nil {
			return fmt.Errorf("load desktop extensions: %w", err)
		}
		// Extension keys include a dot; the standalone loader only accepts slugs.
		for name, text := range prompts {
			extras.Prompts[name] = text
		}
		for name, text := range extras.Prompts {
			item := command.Descriptor{ID: command.ID("prompt." + name), Title: "Insert prompt: " + name, Slash: "/prompt." + name}
			c.actions = append(c.actions, workbenchAction{item, func(c *chats, _ *f.UI) { c.appendDraft(text) }})
		}
		panels, err := command.LoadUserPanels()
		if err != nil {
			return fmt.Errorf("load review panels: %w", err)
		}
		for name, tools := range panels {
			extras.Panels[name] = tools
		}
		for name, tools := range extras.Panels {
			item := command.Descriptor{ID: command.ID("panel." + name), Slash: "/panel." + name, Title: "Review panel: " + name}
			c.actions = append(c.actions, workbenchAction{item, func(c *chats, _ *f.UI) { c.openReview(reviewFilter{name: name, tools: tools}) }})
		}
	}
	// Keep pre-registered descriptors, but never configure a registry shared
	// by other windows. The launch platform's built-ins are replaced here.
	defaults := c.commandRegistry.Snapshot()
	for _, action := range c.actions {
		item := action.Descriptor
		item.Contexts = []string{workbenchContext}
		defaults = append(defaults, item)
	}
	// These combinations belong to text editors, selection, settings, the
	// terminal, or draft submission, which keep their existing input paths.
	var reserved []string
	for _, key := range []string{"A", "C", "F", "S", "T", "V", "X", "Y", "Z", ",", "Enter"} {
		reserved = append(reserved, "Ctrl+"+key, "Ctrl+Shift+"+key)
	}
	// A custom binding that predates the navigation defaults keeps its key.
	// Validate the user's own bindings first (including deliberate unbinds),
	// then offer only shortcuts not already in use in this context.
	if len(profile.Keybindings) > 0 {
		suggested := make(map[int]string)
		for i, item := range defaults {
			if _, set := profile.Keybindings[string(item.ID)]; set {
				continue
			}
			switch item.ID {
			case "session.next", "session.previous", "session.attention", "inspector.next-failure", "inspector.back", "draft.focus":
				suggested[i] = item.Shortcut
				defaults[i].Shortcut = ""
			}
		}
		custom := command.NewRegistry()
		if err := custom.Configure(defaults, profile.Keybindings, reserved...); err != nil {
			return fmt.Errorf("configure user shortcuts: %w", err)
		}
		for i, chord := range suggested {
			if _, taken := custom.Resolve(chord, workbenchContext); !taken {
				defaults[i].Shortcut = chord
			}
		}
	}
	registry := command.NewRegistry()
	if err := registry.Configure(defaults, profile.Keybindings, reserved...); err != nil {
		return fmt.Errorf("configure workbench shortcuts: %w", err)
	}
	c.commandRegistry = registry
	if platform != nil {
		windowPlatform := *platform
		windowPlatform.Commands = registry
		windowPlatform.Config = profile
		c.launch.Platform = &windowPlatform
	}
	return nil
}

func (c *chats) orderedCommands() []command.Descriptor {
	items := c.commandRegistry.Snapshot()
	if c.launch.Platform == nil {
		return items
	}
	profile := c.launch.Platform.Config
	for i := range items {
		id := "command." + string(items[i].ID)
		items[i].Title = cmp.Or(profile.Labels[id], items[i].Title)
	}
	slices.SortStableFunc(items, func(a, b command.Descriptor) int {
		return profile.CompareOrder("command."+string(a.ID), "command."+string(b.ID))
	})
	return items
}

// Called only after the settings, modal and terminal handlers have had first use
// of the event. Returning false leaves the key with the currently focused widget.
func (c *chats) commandKey(u *f.UI, k f.Key, mod f.Modifiers) bool {
	if mod.Alt || u.Visible("vault-confirm") {
		return false
	}
	primary := mod.Control || mod.Meta
	if primary && !mod.Shift && k == f.KeyC && c.mark.available.Get() && u.Focused() == c.mark.owner {
		c.copySelection(u)
		return true
	}
	shortcut := string(k)
	if primary {
		if mod.Shift {
			shortcut = "Ctrl+Shift+" + shortcut
		} else {
			shortcut = "Ctrl+" + shortcut
		}
	} else if mod.Shift || len(k) < 2 || k[0] != 'f' { // Only F1–F12 can be bare shortcuts.
		return false
	}
	item, ok := c.commandRegistry.Resolve(shortcut, workbenchContext)
	return ok && c.runCommand(u, item.ID)
}

func (c *chats) runCommand(u *f.UI, id command.ID) bool {
	for _, action := range c.actions {
		if action.ID == id {
			action.run(c, u)
			return true
		}
	}
	return false
}
