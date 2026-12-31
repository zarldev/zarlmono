package ui_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
)

func TestGitCompareManagedWorktree(t *testing.T) {
	root, git := workspacePickerRepo(t)
	s := openScreen(t, session.Launch{Root: root})
	s.click("inspect-git")
	s.wait()
	if s.v.UI.Visible("git-compare") {
		t.Fatal("shared checkout exposed a managed comparison", s.accessible())
	}

	openWorkspacePicker(s)
	s.click("workspace-isolate")
	s.click("workspace-create")
	s.wait()
	trees, err := workspace.List(t.Context(), root)
	if err != nil || len(trees) != 2 {
		t.Fatalf("expected one isolated checkout: %v, %v", trees, err)
	}
	managed := trees[1].Root
	managedGit := func(args ...string) string {
		t.Helper()
		return git(append([]string{"-C", managed}, args...)...)
	}

	s.click("inspect-git")
	s.wait()
	s.click("git-compare")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "No net tracked changes") || s.v.UI.Visible("git-copy") {
		t.Fatalf("empty comparison exposed a patch: %s", got)
	}

	writePickerFile(t, filepath.Join(root, "tracked.txt"), "source-only update\n")
	git("commit", "-qam", "advance source")
	writePickerFile(t, filepath.Join(managed, "committed.txt"), "isolated commit\n")
	managedGit("add", "committed.txt")
	managedGit("commit", "-qm", "advance isolated branch")
	writePickerFile(t, filepath.Join(managed, "staged.txt"), "staged addition\n")
	writePickerFile(t, filepath.Join(managed, "tracked.txt"), "intermediate index version\n")
	managedGit("add", "staged.txt", "tracked.txt")
	const secret = "AKIA1234567890ABCDEF"
	writePickerFile(t, filepath.Join(managed, "tracked.txt"), "net working version\ncredential: "+secret+"\n")
	writePickerFile(t, filepath.Join(managed, "private.txt"), "untracked private content\n")
	status := []string{"--no-optional-locks", "status", "--porcelain=v2", "-z"}
	sourceBefore, managedBefore := git(status...), managedGit(status...)
	refsBefore := git("show-ref")

	s.click("git-refresh")
	s.wait()
	got := s.accessible()
	if !strings.Contains(got, "Net tracked preview against the original base") || !strings.Contains(got, "Untracked contents are excluded") ||
		!s.v.UI.Visible("git-return") || s.v.UI.Visible("git-compare") || s.v.UI.Visible("git-recorded") || s.v.UI.Visible("inspector-items") {
		t.Fatalf("expected a separate compare view within Git: %s", got)
	}
	if !strings.Contains(got, "+isolated commit") {
		t.Fatalf("net patch not displayed: %s", got)
	}
	clip := new(testClipboard)
	s.v.UI.Clipboard = clip
	s.click("git-copy")
	for _, want := range []string{"-committed", "+isolated commit", "+staged addition", "+net working version", "[REDACTED]"} {
		if !strings.Contains(clip.text, want) {
			t.Errorf("copied preview missing %q: %s", want, clip.text)
		}
	}
	for _, unwanted := range []string{secret, "source-only update", "intermediate index version", "private.txt", "untracked private content"} {
		if strings.Contains(clip.text, unwanted) || strings.Contains(got, unwanted) {
			t.Errorf("compare leaked %q in the preview or clipboard", unwanted)
		}
	}

	// Start refresh without pumping Update, then switch to the original
	// session. Even a completed worker result must not be applied there.
	u := s.v.UI
	b, ok := u.Bounds("git-refresh")
	if !ok || !u.Visible("git-refresh") {
		t.Fatal("missing compare refresh")
	}
	u.PointerDown(b.X+6, b.Y+8)
	u.PointerUp(b.X+6, b.Y+8)
	if s.v.NextUpdate() < 0 {
		t.Fatal("no pending comparison to cancel")
	}
	s.click("sessions") // First tab is the source workspace.
	s.wait()
	if got := s.accessible(); strings.Contains(got, "Compare base") || s.v.UI.Visible("git-copy") || s.text("workspace") != root {
		t.Fatalf("comparison survived switching to the source session: %s", got)
	}

	clickNamedRow(t, s, managed)
	s.wait()
	if !s.v.UI.Visible("git-compare") || s.v.UI.Visible("git-return") {
		t.Fatal("returning to the isolated session did not open regular Git status", s.accessible())
	}
	s.click("git-compare")
	s.wait()
	s.click("git-return")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "staged  ·  tracked.txt") || !strings.Contains(got, "unstaged  ·  tracked.txt") || s.v.UI.Visible("git-copy") {
		t.Fatalf("Return did not restore regular Git review: %s", got)
	}
	if git(status...) != sourceBefore || managedGit(status...) != managedBefore || git("show-ref") != refsBefore {
		t.Fatal("comparison or navigation changed Git status or refs")
	}
}
