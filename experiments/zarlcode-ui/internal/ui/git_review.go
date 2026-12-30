package ui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

const gitUntrackedBody = "Untracked file.\nContents are not loaded."

// Review one side of the index at a time, even for a path changed on both sides.
type gitEntry struct {
	file   workspace.File
	staged bool
}

func (e gitEntry) label() string {
	side := "unstaged"
	if e.file.Untracked {
		side = "untracked"
	} else if e.staged {
		side = "staged"
	}
	return side + "  ·  " + transcript.EscapeToolInputControls(e.file.Path)
}

type gitResult struct {
	branch     string
	candidates []string
	entries    []gitEntry
	selected   int
	body       string
	copyable   bool
	comparing  bool
}

type gitReview struct {
	gitResult
	linkSession           int
	canSwitch             *f.Property[bool]
	canCompare, canReturn *f.Property[bool]
	gitLinkVisible        *f.Property[bool]
	recordedVisible       *f.Property[bool]
	cancel                context.CancelFunc
	pending               chan gitResult
}

func gitProblem(err error) string {
	switch {
	case errors.Is(err, workspace.ErrNotRepository):
		return "Open the root of a Git worktree to review changes."
	case errors.Is(err, exec.ErrNotFound):
		return "Git is not installed or not on PATH."
	case errors.Is(err, context.DeadlineExceeded):
		return "Git timed out. Refresh to try again."
	case errors.Is(err, workspace.ErrOutputLimit):
		return "This workspace exceeded the Git review limit."
	default:
		return "Git review unavailable. Check workspace access and refresh."
	}
}

// Only one request is active per window. Cancellation joins the worker;
// it never touches UI state, even if the user leaves before completion.
func (g *gitReview) stop() {
	if g.pending != nil {
		g.cancel()
		<-g.pending
		g.pending, g.cancel = nil, nil
	}
}

func (g *gitReview) request(run func(context.Context) gitResult) {
	g.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	result := make(chan gitResult, 1)
	g.pending, g.cancel = result, cancel
	go func() {
		defer cancel()
		result <- run(ctx)
	}()
}

func (g *gitReview) reset() {
	g.stop()
	g.gitResult = gitResult{selected: -1}
}

func (c *chats) gitRoot() string {
	return filepath.Join(c.launch.Root, c.items[c.current].gitChild)
}

func (c *chats) refreshGit(path string) {
	g := &c.inspector.gitReview
	g.linkSession = c.current
	root := c.gitRoot()
	discover := c.items[c.current].gitChild == ""
	g.gitResult = gitResult{selected: -1, body: "Reading local Git status…"}
	g.request(func(ctx context.Context) gitResult {
		s, err := workspace.Inspect(ctx, root)
		if discover && errors.Is(err, workspace.ErrNotRepository) {
			candidates, scanErr := workspace.ChildWorktrees(ctx, root)
			if scanErr != nil {
				return gitResult{selected: -1, body: gitProblem(scanErr)}
			}
			if len(candidates) > 0 {
				return gitResult{selected: -1, candidates: candidates, body: "Select a worktree to inspect. Only the Git panel changes; the session stays in " + transcript.EscapeToolInputControls(root) + "."}
			}
			return gitResult{selected: -1, body: "Not a Git worktree: " + transcript.EscapeToolInputControls(root) + ". No worktrees found directly inside. Launch with -workspace pointing at a worktree root."}
		}
		if err != nil {
			return gitResult{selected: -1, body: gitProblem(err)}
		}
		result := gitResult{
			branch:   fmt.Sprintf("%s  ·  ↑%d ↓%d", transcript.EscapeToolInputControls(s.Branch), s.Ahead, s.Behind),
			selected: -1,
			body:     "Working tree clean.",
		}
		for _, file := range s.Files {
			if file.Staged {
				result.entries = append(result.entries, gitEntry{file: file, staged: true})
			}
			if file.Unstaged || file.Untracked {
				result.entries = append(result.entries, gitEntry{file: file})
			}
		}
		if len(result.entries) > 0 {
			result.body = "Select a change to review its local diff."
		}
		if path == "" {
			return result
		}
		// Prefer the staged side when both sides have this exact path. The
		// separate unstaged row remains selectable; both sides are labeled.
		result.selected = slices.IndexFunc(result.entries, func(e gitEntry) bool { return e.file.Path == path })
		if result.selected < 0 {
			result.body = "No current Git change for " + transcript.EscapeToolInputControls(path) + "."
			return result
		}
		return result.withDiff(ctx, root)
	})
}

func (c *chats) compareGit() {
	g := &c.inspector.gitReview
	// Take the managed identity from the selected session, never a Git preview
	// path. The request owns this value even if the selected session changes.
	managed := c.items[c.current].binding.managed
	g.linkSession = c.current
	g.gitResult = gitResult{selected: -1, comparing: true, body: "Reading base comparison…"}
	g.request(func(ctx context.Context) gitResult {
		preview := gitResult{selected: -1, comparing: true}
		review, err := workspace.Compare(ctx, managed)
		switch {
		case err != nil:
			preview.body = gitProblem(err)
		case strings.TrimSpace(review.Diff) == "":
			preview.body = "No net tracked changes against the original base."
		default:
			preview.body = redactGitPreview(review.Diff)
			preview.copyable = true
		}
		return preview
	})
	c.syncInspector()
}

func (g *gitReview) selectFile(root string, index int) {
	g.stop()
	g.selected = index
	g.copyable = false
	if g.entries[index].file.Untracked {
		g.body = gitUntrackedBody
		return
	}
	g.body = "Reading diff…"
	state := g.gitResult
	g.request(func(ctx context.Context) gitResult {
		return state.withDiff(ctx, root)
	})
}

func (r gitResult) withDiff(ctx context.Context, root string) gitResult {
	entry := r.entries[r.selected]
	if entry.file.Untracked {
		r.body = gitUntrackedBody
		return r
	}
	body, err := workspace.Diff(ctx, root, entry.file, entry.staged)
	switch {
	case err != nil:
		r.body = gitProblem(err)
	case strings.TrimSpace(body) == "":
		r.body = "No diff available. Refresh to check the current state."
	default:
		r.copyable = true
		r.body = redactGitPreview(body)
	}
	return r
}

func redactGitPreview(body string) string {
	return transcript.EscapeToolInputControls(transcript.RedactToolInputText(tools.RedactSecrets(ansi.Strip(body))))
}

func (c *chats) pollGit() bool {
	g := &c.inspector.gitReview
	// A tab or session may have changed before the read was consumed.
	if g.pending != nil && (g.linkSession != c.current || c.items[c.current].tab != InspectorTabs.GIT || !c.inspector.visible.Get()) {
		g.reset()
		return false
	}
	select {
	case result := <-g.pending:
		g.pending, g.cancel = nil, nil
		g.gitResult = result
		c.syncInspector()
		return true
	default:
		return false
	}
}
