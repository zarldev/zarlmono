package ui_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

func checkWorkbenchAppearance(t *testing.T, preset string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), strings.Repeat("long-project-", 8))
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, session.Launch{Root: root})
	u := s.v.UI
	workspace, ok := u.Lookup("workspace")
	if !ok || !strings.Contains(workspace.Tooltip, root) {
		t.Fatal("the full workspace path must be reachable when truncated")
	}
	s.capture("workbench-" + preset)
	u.ReducedMotion = true
	if err := s.r.SetTextScale(1.5); err != nil {
		t.Fatal(err)
	}
	if err := u.SetTextScale(1.5); err != nil {
		t.Fatal(err)
	}
	layoutResizeScreen(t, s, 640, true)
	end := 0.0
	for _, id := range []string{"home", "sidebar-toggle", "new", "session-context", "commands", "inspector-toggle"} {
		b := resizeBounds(t, u, id)
		if b.X < end || b.X+b.W > 640 || b.W < 24 {
			t.Fatalf("%s compact header: %s=%v after %g", preset, id, b, end)
		}
		end = b.X + b.W
	}
	s.capture("compact-" + preset)
}

func TestSessionHeaderContext(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	for _, width := range []int{1280, 1000, 640, 960} {
		if err := s.v.Layout(width, 710); err != nil {
			t.Fatal(err)
		}
		u := s.v.UI
		u.Flush()
		u.Update(s.elapsed)
		if err := u.Layout(f.Rect{W: float64(width), H: 710}); err != nil {
			t.Fatal(err)
		}
		header, _ := u.Bounds("session-header")
		title, _ := u.Bounds("title")
		workspace, _ := u.Bounds("workspace")
		if title.X != workspace.X || title.Y+title.H > workspace.Y || u.Visible("tool-view") {
			t.Errorf("%d: misplaced header context title=%v workspace=%v tool-view=%v", width, title, workspace, u.Visible("tool-view"))
		}
		if mark, ok := u.Bounds("session-header-mark"); !ok || mark.Y+mark.H/2 != header.Y+header.H/2 {
			t.Errorf("%d: Carbon Copy mark %v not centred in %v", width, mark, header)
		}
		for _, id := range []string{"sidebar-toggle", "new", "commands", "inspector-toggle", "settings"} {
			b, ok := u.Bounds(id)
			if !ok || b.W != b.H || b.H != 32 || b.Y+b.H/2 != header.Y+header.H/2 {
				t.Errorf("%d: %s not centred: %v in %v", width, id, b, header)
			}
		}
		gear, _ := u.Bounds("settings")
		inspector, _ := u.Bounds("inspector-toggle")
		if !u.Visible("settings") || gear.X < inspector.X+inspector.W || gear.X+gear.W > header.X+header.W {
			t.Errorf("%d: settings not at the right of the header: %v", width, gear)
		}
		draft, _ := u.Bounds("draft")
		for _, id := range []string{"agent-status", "turn-progress", "running-processes", "inspect-output", "activity-position"} {
			if u.Visible(id) {
				t.Errorf("%d empty session shows %s", width, id)
			}
		}
		for _, id := range []string{"attach-image", "paste-image", "send"} {
			b, ok := u.Bounds(id)
			if !ok || b.W < 20 || b.X < draft.X-1 || b.X+b.W > draft.X+draft.W+1 || b.Y < draft.Y+draft.H {
				t.Errorf("%d composer action %s=%v outside draft alignment %v", width, id, b, draft)
			}
		}
		hint, _ := u.Bounds("draft-hint")
		send, _ := u.Bounds("send")
		if !u.Visible("draft-hint") || hint.X < draft.X || hint.X+hint.W > send.X || hint.Y < draft.Y+draft.H {
			t.Errorf("%d shortcut hint %v not alongside draft actions %v", width, hint, send)
		}
		for _, id := range []string{"title", "workspace", "commands", "inspector-toggle"} {
			b, ok := u.Bounds(id)
			if !ok || !u.Visible(id) || b.W < 12 || b.Y < header.Y || b.Y+b.H > header.Y+header.H+1 || b.X+b.W > float64(width)+1 {
				t.Errorf("%d header %v, %s=%v", width, header, id, b)
			}
		}
	}
}

func TestComposerPrefixDiscovery(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	s.click("draft")
	s.v.UI.TextInput("/ag")
	s.frames(3)
	pressCommandKey(t, s, f.KeyTab, f.Modifiers{})
	state, err := s.v.UI.CommandState("actions")
	if err != nil {
		t.Fatal(err)
	}
	if !s.v.UI.Visible("palette") || !slices.Equal(state.VisibleIDs, []string{"command:inspector.agents", "command:profile.agent"}) {
		t.Fatalf("prefix results: %+v", state)
	}
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	if got := s.text("draft"); got != "/ag" {
		t.Fatal("cancel lost prefix:", got)
	}
	s.click("draft")
	pressCommandKey(t, s, f.KeyTab, f.Modifiers{})
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if s.text("draft") != "" || !strings.HasPrefix(s.text("inspect-heading"), "Agent runs") {
		t.Fatal("completion not applied", s.accessible())
	}
}

func TestWorktreePicker(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	for _, name := range []string{"first", "second"} {
		cmd := exec.CommandContext(t.Context(), "git", "init", "-q", "-b", "branch-"+name, filepath.Join(root, name))
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture: %s %v", data, err)
		}
		if err := os.WriteFile(filepath.Join(root, name, name+".md"), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := openScreen(t, session.Launch{Root: root})
	s.click("inspect-git")
	s.wait()
	for _, name := range []string{"first", "second"} {
		clickNamedRow(t, s, "worktree  ·  "+name)
		s.wait()
		if got := s.accessible(); !strings.Contains(got, "branch-"+name) || !strings.Contains(got, "untracked  ·  "+name+".md") || s.text("workspace") != root {
			t.Fatalf("wrong workspace: %s", got)
		}
		s.click("git-worktrees")
		s.wait()
	}
}
