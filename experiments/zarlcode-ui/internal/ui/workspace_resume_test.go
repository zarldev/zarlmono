package ui_test

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBusyWorktreeLauncherPreservesPrompt(t *testing.T) {
	root, git := workspacePickerRepo(t)
	other := filepath.Join(t.TempDir(), "other checkout")
	git("worktree", "add", "-q", "-b", "other", "--", other)
	provider := interactiveStreams{requests: make(chan liveRequest, 2)}
	launch := sessionLaunch(t, provider)
	launch.Root = root
	s := openScreen(t, launch)
	s.click("skip")
	first := provider.start(t, s, "first task")
	s.click("home")
	s.click("start-prompt")
	s.v.UI.TextInput("separate task")
	s.frames(2)
	s.click("start-new")
	waitForFrame(t, s, func() bool { return s.v.UI.Visible("workspace-choices") })
	clickNamedRow(t, s, other)
	waitForFrame(t, s, func() bool { return !s.v.UI.Visible("workspace-picker") })
	if got := s.text("draft"); got != "separate task" || !strings.Contains(s.text("workspace"), other) {
		t.Fatalf("draft or workspace not preserved: %q, %q", got, s.text("workspace"))
	}
	first.output <- "first task finished"
	close(first.output)
	s.wait()
	if len(provider.requests) != 0 {
		t.Fatal("launcher submitted an extra turn before confirmation")
	}
	s.click("home")
	if got := s.text("start-prompt"); got != "" {
		t.Fatalf("launcher kept a duplicate prompt %q", got)
	}
}

func TestResumedSessionKeepsCheckout(t *testing.T) {
	root, git := workspacePickerRepo(t)
	other := filepath.Join(t.TempDir(), "other checkout")
	git("worktree", "add", "-q", "-b", "other", "--", other)
	launch := sessionLaunch(t, runFixture{})
	launch.Root = root
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("recorded session")
	s.frames(2)
	s.click("start-new")
	s.wait()
	rows, err := launch.Store.ListSessionSummaries(t.Context(), root)
	if err != nil || len(rows) != 1 {
		t.Fatalf("session not saved at fixture root: %v, %d records", err, len(rows))
	}
	resumed := openScreen(t, launch)
	resumed.click("recent")
	resumed.wait()
	openWorkspacePicker(resumed)
	if !strings.Contains(resumed.text("workspace-source"), root) {
		t.Fatal("lost checkout on resume", resumed.accessible())
	}
	clickNamedRow(t, resumed, other)
	resumed.wait()
	clickNamedRow(t, resumed, "recorded session")
	if !strings.Contains(resumed.text("workspace"), root) {
		t.Fatal("lost checkout on switch", resumed.accessible())
	}
}
