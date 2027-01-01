package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

// The execution root is chosen before opening a runner. A Git preview's
// gitChild is deliberately not consulted when launching a tool or a shell.
type workspaceBinding struct {
	root, branch string
	readOnly     bool
	git          bool // a selected Git checkout must retain its .git entry
	managed      workspace.Managed
	removed      bool
}

func (b workspaceBinding) label() string {
	text := transcript.EscapeToolInputControls(b.root)
	if b.removed {
		return "Removed · " + text
	}
	if b.branch != "" {
		text = transcript.EscapeToolInputControls(b.branch) + " · " + text
	}
	if b.readOnly {
		return "Read only · " + text
	}
	if b.managed.Root != "" {
		return "Isolated · " + text
	}
	return text
}

func (c *chats) currentLaunch() session.Launch { return c.launchFor(c.current) }

func (c *chats) launchFor(index int) session.Launch {
	launch := c.workspaces.base
	binding := c.items[index].binding
	launch.Root, launch.ReadOnly = binding.root, launch.ReadOnly || binding.readOnly || binding.removed
	return launch
}

func (c *chats) needsWorkspaceChoice() bool {
	b := c.items[c.current].binding
	if b.removed || b.requiresGit() && !b.available() {
		return true
	}
	// In a repository, ask before sharing an execution root already in use.
	// The Git inspector's independently selected preview is not that root.
	return c.workspaceBusy(b.root) && b.hasGitMarker()
}

func (c *chats) allowTurn(index int) bool {
	b := c.items[index].binding
	if !b.removed && (!b.requiresGit() || b.available()) {
		return true
	}
	if index == c.current {
		c.status.Set("Worktree unavailable · choose another workspace")
	}
	return false
}

func (b workspaceBinding) available() bool {
	if b.requiresGit() {
		// Discovery lists real directories only. Don't follow a project
		// replaced by a symlink while the picker or conversation was open.
		info, err := os.Lstat(b.root)
		return err == nil && info.IsDir() && b.hasGitMarker()
	}
	info, err := os.Stat(b.root)
	return err == nil && info.IsDir()
}

func (b workspaceBinding) requiresGit() bool { return b.git || b.managed.Root != "" }

func (b workspaceBinding) hasGitMarker() bool {
	if b.root == "" {
		return false
	}
	info, err := os.Lstat(filepath.Join(b.root, ".git"))
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}

func (c *chats) workspaceButton(u *f.UI) f.Element {
	binding := c.items[c.current].binding
	c.workspaces.label = f.NewProperty(binding.label())
	button := f.Button("Workspace").ID("workspace").Variant(f.Ghost).FontSize(metaSize).
		BindText(c.workspaces.label).WithTooltip(c.workspaceHint(binding)).
		WithTooltipOptions(f.TooltipOptions{Side: f.TooltipBottom, MaxWidth: 520}).
		OnClick(func() { c.openWorkspaces(u) }).MinWidth(f.Px(0)).Height(f.TextPx(22))
	button.Widget.PaintControl = func(r *f.Renderer, w *f.Widget, state f.ControlState) bool {
		b := w.Bounds
		r.Button(b, "", f.Ghost, state.State)
		// Match the title's text inset, not a skin's button label inset.
		b.X += spaceXS
		b.W -= 2 * spaceXS
		r.DrawIconLabel(b, w.Text, f.IconSlots{}, f.TextProps{Size: metaSize, Weight: 400}, muted)
		return true
	}
	return button
}

func (c *chats) workspaceHint(binding workspaceBinding) string {
	return transcript.EscapeToolInputControls(binding.root) + "\n" +
		c.commandHint("session.worktree", "Choose workspace or create worktree")
}

func (c *chats) syncWorkspaceHeader() {
	binding := c.items[c.current].binding
	c.workspaces.label.Set(binding.label())
	button, _ := c.inspector.ui.Lookup("workspace")
	button.Tooltip = c.workspaceHint(binding)
}

// Restore the selected session's window-level projections. Work arriving in
// the background always uses launchFor(i), never these selected-view settings.
func (c *chats) activateWorkspace(previous session.Launch) {
	launch := c.currentLaunch()
	c.launch.Root, c.launch.ReadOnly = launch.Root, launch.ReadOnly
	c.syncWorkspaceHeader()
	c.switchTerminal()
	if previous.Root == c.launch.Root {
		return
	}
	inv := &c.inspector.inventory
	inv.close()
	inv.inventoryResult = inventoryResult{}
	inv.nextKind, inv.nextName = "", ""
	c.slashSuggestions.inventoryChanged = true
	if c.items[c.current].tab == InspectorTabs.CATALOG {
		inv.refresh(c.launch.Root)
	}
	c.workspaces.activateCommands(c)
	if c.launch.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c.updateTarget(ctx)
		cancel()
	}
}

func (w *workspaceDialog) activateCommands(c *chats) {
	// Each worktree may have different user-owned command overrides. Never
	// feed the previous window's resolved overrides into the next workspace.
	c.launch.Platform = w.base.Platform
	c.commandRegistry = w.registry
	if err := w.initCommands(); err != nil {
		c.launch.Platform = nil
		c.commandRegistry = w.registry
		if fallback := w.initCommands(); fallback != nil {
			c.inspector.ui.Announce("Command registration unavailable")
			return
		}
		c.inspector.ui.Announce("Workspace overrides unavailable · using default commands")
	}
}

func (c *chats) attached(root string) bool {
	for i := range c.items {
		b := c.items[i].binding
		if !b.removed && b.root == root {
			return true
		}
	}
	return false
}

func (c *chats) workspaceBusy(root string) bool {
	for i := range c.items {
		item := &c.items[i]
		if item.binding.root != root || item.binding.removed {
			continue
		}
		if item.thread.Busy() || c.terminalInUse(i) || len(item.thread.Queued()) != 0 {
			return true
		}
		for _, p := range item.thread.Processes() {
			if p.Running {
				return true
			}
		}
	}
	return false
}

func (c *chats) retireWorkspace(root string) {
	for i := range c.items {
		s := &c.items[i]
		if s.binding.root == root {
			s.thread.Close()
			s.binding.removed = true
		}
	}
	c.launch.ReadOnly = true
	c.syncWorkspaceHeader()
	c.controls()
}

func workspaceName(root, branch string) string {
	name := filepath.Base(root)
	if branch != "" {
		name = fmt.Sprintf("%s  ·  %s", name, branch)
	}
	return transcript.EscapeToolInputControls(name)
}
