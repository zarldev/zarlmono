package ui

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

const (
	workspaceChoices    = "workspace-choices"
	workspaceProjects   = "workspace-projects"
	workspaceReadLimit  = 5 * time.Second
	workspaceBuildLimit = 20 * time.Second
	workspaceChoiceCap  = 128
)

var errWorkspaceUnavailable = errors.New("workspace is no longer available")

type workspaceResult struct {
	projects  []string
	project   workspaceBinding
	worktrees []workspace.Worktree
	binding   workspaceBinding
	err       error
}

// The view owns one worker, including after dismissal until its result drains.
// Workers only use captured values; only the view can attach a new session.
type workspaceDialog struct {
	base         session.Launch
	registry     *command.Registry
	label        *f.Property[string]
	initCommands func() error

	shown, share, search, create, confirm *f.Property[bool]
	notice, sourceLabel                   *f.Property[string]
	source, parent                        workspaceBinding
	projects                              []string
	browse, back                          *f.Property[bool]
	registeredRoot, draft                 string
	origin                                int
	choices                               []workspace.Worktree
	canCreate, creating                   bool
	pending                               chan workspaceResult
	cancel                                context.CancelFunc
}

func (c *chats) workspacePicker(u *f.UI) f.Element {
	w := &c.workspaces
	// Install at mount time: the static command table includes the workspace
	// picker and new-session actions, which themselves switch workspaces.
	w.initCommands = c.initCommands
	w.shown, w.share, w.search = f.NewProperty(false), f.NewProperty(false), f.NewProperty(false)
	w.create, w.confirm = f.NewProperty(false), f.NewProperty(false)
	w.browse, w.back = f.NewProperty(false), f.NewProperty(false)
	w.notice, w.sourceLabel = f.NewProperty(""), f.NewProperty("")
	menu := func(id, placeholder string, visible *f.Property[bool], selectItem func(int)) f.Element {
		return f.NewCommand(f.CommandProps{
			Options: f.CommandOptions{Placeholder: placeholder, EmptyText: "No matches", Loop: true},
			OnSelect: func(choice f.CommandSelection) {
				if index, err := strconv.Atoi(choice.ID); err == nil && index >= 0 && visible.Get() && w.pending == nil && w.shown.Get() && w.origin == c.current {
					selectItem(index)
				}
			},
		}).ID(id).Height(f.Px(180)).BindVisible(visible)
	}
	return f.Dialog(
		label("", muted).ID("workspace-source").BindText(w.sourceLabel).MinWidth(f.Px(0)),
		f.FlexRow(
			f.Button("New isolated worktree…").ID("workspace-isolate").Variant(f.Outline).BindVisible(w.create).OnClick(func() { c.confirmWorkspaceCreation(u) }),
		).Gap(spaceSM),
		menu(workspaceProjects, "Find a project folder…", w.browse, func(index int) {
			if index < len(w.projects) {
				w.inspectProject(w.projects[index])
			}
		}),
		menu(workspaceChoices, "Find an existing worktree…", w.search, func(index int) {
			if index < len(w.choices) {
				c.chooseExistingWorkspace(u, w.choices[index])
			}
		}),
		label("", muted).ID("workspace-status").BindText(w.notice).MinWidth(f.Px(0)),
		f.FlexRow(
			f.Button("← Projects").ID("workspace-back").Variant(f.Ghost).BindVisible(w.back).OnClick(func() {
				w.source = w.parent
				w.discover()
			}),
			f.Button("Cancel").ID("workspace-cancel").Variant(f.Ghost).CloseTarget("workspace-picker"), space(),
			f.Button("Start session here").ID("workspace-shared").BindVisible(w.share).OnClick(func() { c.chooseSharedWorkspace(u) }),
			f.Button("Create branch and worktree").ID("workspace-create").BindVisible(w.confirm).OnClick(func() { c.createWorkspace(u) }),
		).Gap(spaceSM),
	).ID("workspace-picker").Title("Choose workspace for a new session").
		Description("Your current session and draft stay where they are. Other sessions may edit files in the same checkout.").
		BindOpen(w.shown).OnOpenChange(func(open bool) {
		if !open && w.pending != nil {
			w.cancel()
		}
	})
}

func (c *chats) openWorkspaces(u *f.UI) { c.openWorkspacesWithDraft(u, "") }

// A caller can seed the new draft without submitting it to the old session
// (or starting a turn before the user has chosen a workspace).
func (c *chats) openWorkspacesWithDraft(u *f.UI, draft string) bool {
	w := &c.workspaces
	if w.shown.Get() || c.modelPicker.shown.Get() || c.settings.shown.Get() || c.startPage.shown.Get() || c.palette.Get() || c.tray.editing.Get() {
		return false
	}
	if w.pending != nil {
		u.Announce("Wait for the previous workspace operation to finish.")
		return false
	}
	w.origin, w.draft = c.current, draft
	w.source = c.items[c.current].binding
	if w.source.removed || w.source.requiresGit() && !w.source.available() {
		root := w.source.managed.Source
		if root == "" {
			root = w.base.Root
		}
		w.source = workspaceBinding{root: root, readOnly: w.source.readOnly || w.base.ReadOnly}
	}
	w.parent = w.source
	w.shown.Set(true)
	w.discover()
	return true
}

// Listing the parent never runs Git inside a child until it is selected.
func (w *workspaceDialog) discover() {
	w.registeredRoot, w.choices, w.projects, w.canCreate = "", nil, nil, false
	w.sourceLabel.Set(w.source.label())
	root := w.source.root
	w.request(workspaceReadLimit, false, func(ctx context.Context) workspaceResult {
		worktrees, err := workspace.List(ctx, root)
		if errors.Is(err, workspace.ErrNotRepository) {
			projects, scanErr := workspace.ChildWorktrees(ctx, root)
			if scanErr != nil || len(projects) > 0 {
				return workspaceResult{projects: projects, err: scanErr}
			}
		}
		return workspaceResult{worktrees: worktrees, err: err}
	})
	w.notice.Set("Looking for projects and registered worktrees…")
}

func (w *workspaceDialog) inspectProject(name string) {
	project := workspaceBinding{root: filepath.Join(w.parent.root, name), git: true, readOnly: w.parent.readOnly}
	w.notice.Set("Checking the selected project…")
	w.request(workspaceReadLimit, false, func(ctx context.Context) workspaceResult {
		if !project.available() {
			return workspaceResult{err: errWorkspaceUnavailable}
		}
		trees, err := workspace.List(ctx, project.root)
		if err != nil {
			return workspaceResult{err: err}
		}
		if trees[0].Prunable {
			return workspaceResult{err: errWorkspaceUnavailable}
		}
		return workspaceResult{project: project, worktrees: trees}
	})
}

func (w *workspaceDialog) showProjects(u *f.UI, projects []string) {
	w.projects = projects
	items := make([]f.CommandItem, 0, len(projects))
	for index, name := range projects {
		items = append(items, f.CommandItem{ID: strconv.Itoa(index), Text: transcript.EscapeToolInputControls(name)})
	}
	if u.SetCommandItems(workspaceProjects, items) != nil || u.SetCommandQuery(workspaceProjects, "") != nil {
		w.projects = nil
		w.notice.Set("Project search unavailable.")
	} else {
		w.notice.Set("Choose a project to see its worktrees, or share the parent folder.")
		u.Post(func() {
			if w.shown.Get() && w.browse.Get() {
				u.FocusWidget(workspaceProjects)
			}
		})
	}
	w.restoreChoices()
}

func (w *workspaceDialog) request(limit time.Duration, creating bool, run func(context.Context) workspaceResult) {
	w.share.Set(false)
	w.browse.Set(false)
	w.back.Set(false)
	w.search.Set(false)
	w.create.Set(false)
	w.confirm.Set(false)
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	result := make(chan workspaceResult, 1)
	w.pending, w.cancel, w.creating = result, cancel, creating
	go func() {
		value := run(ctx)
		cancel()
		result <- value
	}()
}

func (c *chats) chooseSharedWorkspace(u *f.UI) {
	w := &c.workspaces
	if !w.shown.Get() || w.pending != nil || w.origin != c.current || !w.share.Get() {
		return
	}
	binding := w.source
	w.notice.Set("Checking the shared workspace…")
	w.request(workspaceReadLimit, false, func(ctx context.Context) workspaceResult {
		available := binding.available()
		if err := ctx.Err(); err != nil {
			return workspaceResult{err: err}
		}
		if !available {
			return workspaceResult{err: errWorkspaceUnavailable}
		}
		return workspaceResult{binding: binding}
	})
	u.Post(func() { u.FocusWidget("workspace-cancel") })
}

func (c *chats) chooseExistingWorkspace(u *f.UI, picked workspace.Worktree) {
	w := &c.workspaces
	if !w.shown.Get() || w.pending != nil || w.origin != c.current || !w.search.Get() {
		return
	}
	source := w.registeredRoot
	readOnly := w.source.readOnly
	// Preserve managed identity when a known checkout is reused as an existing one.
	var managed workspace.Managed
	for i := range c.items {
		binding := c.items[i].binding
		if binding.root == picked.Root && !binding.removed {
			if binding.managed.Root != "" {
				managed = binding.managed
			}
			readOnly = readOnly || binding.readOnly
		}
	}
	w.notice.Set("Checking the selected worktree…")
	w.request(workspaceReadLimit, false, func(ctx context.Context) workspaceResult {
		binding := workspaceBinding{root: picked.Root, git: true, readOnly: readOnly, managed: managed}
		if !binding.available() {
			return workspaceResult{err: errWorkspaceUnavailable}
		}
		list, err := workspace.List(ctx, picked.Root)
		if err != nil {
			return workspaceResult{err: err}
		}
		checkout := list[0]
		if checkout.Root != picked.Root || checkout.Prunable || checkout.Head == "" || !slices.ContainsFunc(list, func(entry workspace.Worktree) bool { return entry.Root == source }) {
			return workspaceResult{err: errWorkspaceUnavailable}
		}
		binding.branch = worktreeBranch(checkout)
		return workspaceResult{binding: binding}
	})
	u.Post(func() { u.FocusWidget("workspace-cancel") })
}

func (c *chats) confirmWorkspaceCreation(u *f.UI) {
	w := &c.workspaces
	if !w.shown.Get() || w.pending != nil || w.origin != c.current || !w.create.Get() {
		return
	}
	w.share.Set(false)
	w.search.Set(false)
	w.create.Set(false)
	w.confirm.Set(true)
	w.notice.Set("Create a new branch and checkout from the source’s committed HEAD? Local edits and untracked files are not copied.")
	u.Post(func() { u.FocusWidget("workspace-cancel") })
}

func (c *chats) createWorkspace(u *f.UI) {
	w := &c.workspaces
	if !w.shown.Get() || w.pending != nil || w.origin != c.current || !w.confirm.Get() || !w.canCreate || w.source.readOnly {
		return
	}
	source := w.source
	registered := w.registeredRoot
	w.notice.Set("Creating worktree… Canceling can leave a branch or worktree behind.")
	w.request(workspaceBuildLimit, true, func(ctx context.Context) workspaceResult {
		if !source.available() {
			return workspaceResult{err: errWorkspaceUnavailable}
		}
		managed, err := workspace.Create(ctx, registered)
		if err != nil {
			return workspaceResult{err: err}
		}
		return workspaceResult{binding: workspaceBinding{root: managed.Root, branch: managed.Branch, git: true, managed: managed}}
	})
	u.Post(func() { u.FocusWidget("workspace-cancel") })
}

func (c *chats) workspaceKey(_ *f.UI, key f.Key) bool {
	if key != f.KeyEscape {
		return false
	}
	w := &c.workspaces
	w.shown.Set(false)
	if w.pending != nil {
		w.cancel()
	}
	return true
}

func (c *chats) pollWorkspace(u *f.UI) bool {
	w := &c.workspaces
	if w.pending == nil {
		return false
	}
	active := w.shown.Get() && w.origin == c.current
	if !active {
		w.cancel()
		w.shown.Set(false)
	}
	select {
	case result := <-w.pending:
		creating := w.creating
		w.pending, w.cancel, w.creating = nil, nil, false
		if !active {
			if creating {
				message := "Creation stopped; a branch or worktree may remain."
				if result.err == nil {
					message = "Worktree created without opening a session: " + result.binding.label()
				}
				c.status.Set(message)
				u.Announce(message)
			}
			return true
		}
		if result.binding.root != "" {
			draft := w.draft
			w.draft = ""
			w.shown.Set(false)
			c.addConversation(u, result.binding, draft)
			// A launcher prompt is moved, not submitted. Keep it on cancellation
			// and only clear the value we just handed to the new conversation.
			if draft != "" && c.startPage.prompt.Get() == draft {
				c.startPage.prompt.Set("")
			}
			return true
		}
		if len(result.projects) > 0 {
			w.showProjects(u, result.projects)
		} else if result.worktrees != nil {
			if result.project.root != "" {
				w.source = result.project
				w.projects = nil
			}
			w.setWorkspaceChoices(u, result.worktrees)
			if result.project.root != "" {
				// The project search input is now hidden. Enter should start here,
				// not select a different checkout or act on the old search.
				u.Post(func() {
					if w.shown.Get() && w.share.Get() && w.origin == c.current {
						u.FocusWidget("workspace-shared")
					}
				})
			}
		} else {
			w.restoreChoices()
			w.notice.Set(workspaceProblem(result.err, creating))
			u.Announce(w.notice.Get())
		}
		return true
	default:
		return false
	}
}

func (w *workspaceDialog) setWorkspaceChoices(u *f.UI, worktrees []workspace.Worktree) {
	source := worktrees[0]
	w.registeredRoot = source.Root
	w.source.branch, w.source.git = worktreeBranch(source), true
	w.sourceLabel.Set(w.source.label())
	w.canCreate = !w.source.readOnly && !source.Prunable && strings.Trim(source.Head, "0") != ""
	items := make([]f.CommandItem, 0, min(len(worktrees)-1, workspaceChoiceCap))
	limited := false
	for _, checkout := range worktrees[1:] {
		if checkout.Prunable || checkout.Head == "" {
			continue
		}
		if len(items) == workspaceChoiceCap {
			limited = true
			break
		}
		label := workspaceBinding{root: checkout.Root, branch: worktreeBranch(checkout)}.label()
		items = append(items, f.CommandItem{ID: strconv.Itoa(len(w.choices)), Text: label})
		w.choices = append(w.choices, checkout)
	}
	w.restoreChoices()
	switch {
	case u.SetCommandItems(workspaceChoices, items) != nil || u.SetCommandQuery(workspaceChoices, "") != nil:
		w.choices = nil
		w.search.Set(false)
		w.notice.Set("Existing worktree search unavailable.")
	case limited:
		w.notice.Set("Only the first " + strconv.Itoa(workspaceChoiceCap) + " registered checkouts are shown.")
	case len(items) == 0:
		w.notice.Set("No additional worktree is needed.")
	default:
		w.notice.Set("Start here or select another checkout above.")
	}
}

func (w *workspaceDialog) restoreChoices() {
	w.browse.Set(len(w.projects) > 0)
	w.back.Set(w.source.root != w.parent.root)
	w.share.Set(!w.source.removed)
	w.create.Set(w.canCreate)
	w.search.Set(len(w.choices) != 0)
}

func (w *workspaceDialog) close() {
	if w.pending != nil {
		w.cancel()
		<-w.pending
		w.pending, w.cancel, w.creating = nil, nil, false
	}
}

func worktreeBranch(tree workspace.Worktree) string {
	if tree.Branch == "" && tree.Head != "" {
		return "(detached)"
	}
	return tree.Branch
}

func workspaceProblem(err error, creating bool) string {
	if creating {
		return "Worktree creation did not complete; a branch or worktree may remain. " + transcript.EscapeToolInputControls(err.Error())
	}
	switch {
	case errors.Is(err, errWorkspaceUnavailable):
		return "The selected checkout is unavailable. Reopen the picker to refresh."
	case errors.Is(err, workspace.ErrNotRepository):
		return "No Git worktrees found at this workspace root."
	case errors.Is(err, exec.ErrNotFound):
		return "Git is not installed or not on PATH."
	case errors.Is(err, context.DeadlineExceeded):
		return "Workspace inspection timed out. Reopen the picker to retry."
	case errors.Is(err, workspace.ErrOutputLimit):
		return "The worktree list exceeded the Git inspection limit."
	default:
		return "Cannot inspect worktree registrations. Check workspace access and reopen the picker."
	}
}
