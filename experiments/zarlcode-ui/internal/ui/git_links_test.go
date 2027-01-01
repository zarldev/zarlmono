package ui_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

func TestGitLinksOpenExactPathAndLatestRecording(t *testing.T) {
	launch, git := recordedGitFixture(t)
	write := func(path, body string) { writeGitFixture(t, launch.Root, path, body) }
	write("other/history.txt", "other committed version")
	git("add", "--", ".")
	git("commit", "-qm", "base")

	s := runRecordedGitTurn(t, launch)
	write("history.txt", "current index version")
	git("add", "--", "history.txt")
	write("history.txt", "current worktree version")
	write("other/history.txt", "different file version")
	status := git("--no-optional-locks", "status", "--porcelain=v2", "-z")

	clickNamedRow(t, s, "▸ ✎ write history.txt")
	clickNamedRow(t, s, "View diff for history.txt")
	if got := s.accessible(); !strings.Contains(got, "+first-revision") || strings.Contains(got, "+second-revision") {
		t.Fatalf("expected the older recording before linking to Git: %s", got)
	}
	s.click("changes-git")
	s.wait()
	checkFileRail(t, s, "inspector-items")
	s.capture("inspector-git-files")
	before := resizeBounds(t, s.v.UI, "inspect-body")
	s.click("changes-tree-toggle")
	if s.v.UI.Visible("inspector-items") || resizeBounds(t, s.v.UI, "inspect-body").W <= before.W {
		t.Fatal("hiding Git files did not widen the patch")
	}
	s.click("changes-tree-toggle")
	checkFileRail(t, s, "inspector-items")
	if got := s.accessible(); !strings.Contains(got, "+current index version") || strings.Contains(got, "+current worktree version") {
		t.Fatalf("link did not select the exact staged path: %s", got)
	}
	if !s.v.UI.Visible("git-recorded") || !s.v.UI.Visible("git-copy") {
		t.Fatalf("missing staged actions: %s", s.accessible())
	}

	clickNamedRow(t, s, "unstaged  ·  history.txt")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "+current worktree version") {
		t.Fatalf("unstaged side is not independently selectable: %s", got)
	}
	s.click("git-recorded")
	if got := s.text("inspect-heading"); got != "recorded  ·  history.txt" {
		t.Fatalf("expected recorded heading, got %q", got)
	}
	s.click("inspect-file")
	if got := s.accessible(); !strings.Contains(got, "second-revision") || strings.Contains(got, "current worktree version") {
		t.Fatalf("expected latest recorded file, not the current worktree: %s", got)
	}
	if got := git("--no-optional-locks", "status", "--porcelain=v2", "-z"); got != status {
		t.Fatalf("navigation changed Git status: got %q, want %q", got, status)
	}

	git("add", "--", "history.txt")
	git("commit", "-qm", "settle recorded path")
	s.click("changes-git")
	s.wait()
	// The narrower patch column may wrap a path across accessible rows.
	if got := strings.ReplaceAll(s.accessible(), "\n", ""); !strings.Contains(got, "No current Git change for history.txt") || s.v.UI.Visible("git-copy") || s.v.UI.Visible("git-recorded") {
		t.Fatalf("old selection or basename fallback survived refresh: %s", got)
	}
	clickNamedRow(t, s, "unstaged  ·  other/history.txt")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "+different file version") || s.v.UI.Visible("git-recorded") {
		t.Fatalf("Git path linked to a different path's recording: %s", got)
	}
}

func TestGitLinksWithholdUntrackedContentAndCancelOnSessionSwitch(t *testing.T) {
	launch, git := recordedGitFixture(t)
	s := runRecordedGitTurn(t, launch)
	writeGitFixture(t, launch.Root, "history.txt", "untracked worktree content")

	s.click("inspect-changes")
	s.click("changes-git")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "Contents are not loaded") || strings.Contains(got, "untracked worktree content") || s.v.UI.Visible("git-recorded") || s.v.UI.Visible("git-copy") {
		t.Fatalf("untracked preview exposed contents or actions: %s", got)
	}

	git("add", "--", "history.txt")
	s.click("inspect-changes")
	// Start a real request without pumping Update. Switch sessions before the
	// original result can be consumed, even if Git has already finished.
	u := s.v.UI
	b, ok := u.Bounds("changes-git")
	if !ok || !u.Visible("changes-git") {
		t.Fatal("missing Changes link")
	}
	u.PointerDown(b.X+6, b.Y+8)
	u.PointerUp(b.X+6, b.Y+8)
	if s.v.NextUpdate() < 0 {
		t.Fatal("no pending Git read to cancel")
	}
	b, ok = u.Bounds("new")
	if !ok || !u.Visible("new") {
		t.Fatal("missing new session button")
	}
	u.PointerDown(b.X+6, b.Y+8)
	u.PointerUp(b.X+6, b.Y+8)
	s.v.Update()
	if s.v.NextUpdate() >= 0 {
		t.Fatal("session switch did not cancel the Git read")
	}
	s.frames(4)

	s.click("inspect-git")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "Select a change") || s.v.UI.Visible("git-copy") {
		t.Fatalf("new session inherited the old Git selection: %s", got)
	}
	clickNamedRow(t, s, "staged  ·  history.txt")
	s.wait()
	if s.v.UI.Visible("git-recorded") {
		t.Fatalf("new session exposed another session's recording: %s", s.accessible())
	}

	// Both sessions now remember the Git tab. Returning to the first one must
	// not retain the second one's selected row, even though the path is shared.
	clickNamedRow(t, s, "Update history.txt twice")
	s.wait()
	if !strings.Contains(s.accessible(), "Select a change") || s.v.UI.Visible("git-recorded") {
		t.Fatalf("returning session inherited the other Git selection: %s", s.accessible())
	}
	clickNamedRow(t, s, "staged  ·  history.txt")
	s.wait()
	if !s.v.UI.Visible("git-recorded") {
		t.Fatalf("returning session lost its own recording: %s", s.accessible())
	}
}

func recordedGitFixture(t *testing.T) (session.Launch, func(...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	launch := sessionLaunch(t, &revisionModel{})
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyProgrammaticTools, "off"); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = launch.Root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fixture Git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "link-fixture")
	git("config", "user.name", "Fixture")
	git("config", "user.email", "fixture@example.invalid")
	git("config", "commit.gpgsign", "false")
	return launch, git
}

func writeGitFixture(t *testing.T, root, path, content string) {
	t.Helper()
	name := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func runRecordedGitTurn(t *testing.T, launch session.Launch) *screen {
	t.Helper()
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("Update history.txt twice")
	s.frames(2)
	s.click("start-new")
	s.wait()
	if got := s.text("inspect-changes"); got != "Changes 1" {
		t.Fatalf("expected a recorded path: %s", s.accessible())
	}
	return s
}
