package ui_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform"
)

func TestInspectorDirectory(t *testing.T) {
	launch := sessionLaunch(t, &revisionModel{})
	launch.Platform = desktopPlatform(t)
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("Inspect a task")
	s.frames(2)
	s.click("start-new")
	s.wait()
	if s.text("turn-duration") == "" || s.text("state") != "ready" {
		t.Fatal("missing separate final duration", s.accessible())
	}
	s.click("inspect-agents")
	if !strings.Contains(s.accessible(), "completed") || s.v.UI.Visible("activity-calls") {
		t.Fatal("missing completed run", s.accessible())
	}
	clickNamedRow(t, s, "↗ #1")
	if !strings.Contains(s.text("inspect-heading"), "write") || !s.v.UI.Visible("activity-follow") {
		t.Fatal("agent link did not pin call", s.accessible())
	}
	if s.v.UI.Visible("inspect-catalog") || !s.v.UI.Visible("inspector-tools") {
		t.Fatal("idle workspace tools should be behind More")
	}
	s.click("inspector-tools")
	s.click("inspect-catalog")
	if got := s.accessible(); !strings.Contains(got, "tool  ·  write") {
		t.Fatal("missing observed tool", got)
	}
	s.click("inspect-live")
	if !strings.Contains(s.text("inspect-heading"), "write") {
		t.Fatal("switch lost pin")
	}
	s.click("new")
	s.click("inspect-agents")
	if strings.Contains(s.accessible(), "↗ #1") || !strings.Contains(s.accessible(), "No live agent") {
		t.Fatal("new session leaked agent details", s.accessible())
	}
}

func desktopPlatform(t *testing.T) *platform.Platform {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p, err := platform.New()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func clickNamedRow(t *testing.T, s *screen, name string) {
	t.Helper()
	for _, node := range s.v.UI.AccessibilityTree() {
		if !strings.Contains(node.Name, name) {
			continue
		}
		b := node.VisibleBounds
		if b.H < 1 || b.W < 1 {
			continue
		}
		x, y := b.X+18, b.Y+b.H/2
		s.v.UI.PointerDown(x, y)
		s.v.UI.PointerUp(x, y)
		s.frames(3)
		return
	}
	t.Fatalf("no visible row for %s: %s", name, s.accessible())
}

func TestGitDirectory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	launch := sessionLaunch(t, &revisionModel{})
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = launch.Root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture Git %v: %s %v", args, out, err)
		}
	}
	git("init", "-q", "-b", "ui-fixture")
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(launch.Root, name), []byte(text+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("tracked.txt", "index version")
	git("add", "--", "tracked.txt")
	write("tracked.txt", "worktree version")
	write("untracked.txt", "not for preview")
	s := openScreen(t, launch)
	s.click("skip")
	s.click("inspect-git")
	s.wait()
	if !strings.Contains(s.accessible(), "ui-fixture") {
		t.Fatal(s.accessible())
	}
	clickNamedRow(t, s, "staged  ·  tracked.txt")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "+index version") || strings.Contains(got, "worktree version") {
		t.Fatalf("wrong index diff: %s", got)
	}
	clickNamedRow(t, s, "unstaged  ·  tracked.txt")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "+worktree version") {
		t.Fatalf("wrong workspace diff: %s", got)
	}
	clip := new(testClipboard)
	s.v.UI.Clipboard = clip
	s.click("git-copy")
	if !strings.Contains(clip.text, "+worktree version") {
		t.Fatal("wrong exported preview", clip.text)
	}
	clickNamedRow(t, s, "untracked  ·  untracked.txt")
	if got := s.accessible(); s.v.UI.Visible("git-copy") || strings.Contains(got, "not for preview") || !strings.Contains(got, "not loaded") {
		t.Fatal(got)
	}
	s.click("git-refresh")
	s.wait()
	if !strings.Contains(s.accessible(), "Select a change") {
		t.Fatal("refresh retained stale selection", s.accessible())
	}
}
