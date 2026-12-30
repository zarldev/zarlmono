package ui_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
	"github.com/zarldev/zarlmono/zarlcode/engine"
)

func TestWorkspacePickerSessionChoices(t *testing.T) {
	root, git := workspacePickerRepo(t)
	existing := filepath.Join(t.TempDir(), "review checkout")
	git("worktree", "add", "-q", "-b", "review", "--", existing)
	writePickerFile(t, filepath.Join(root, "tracked.txt"), "uncommitted\n")
	writePickerFile(t, filepath.Join(root, "untracked.txt"), "private draft\n")
	originalStatus := git("status", "--porcelain")
	originalRefs := git("show-ref")
	originalTrees := git("worktree", "list", "--porcelain")

	prepared := make(chan string, 2)
	s := openScreen(t, session.Launch{Root: root, Prepare: func(_ context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		prepared <- root
		return nil, engine.TargetUpdate{}, errors.New("fixture stops before sending to a provider")
	}})
	s.click("draft")
	s.v.UI.TextInput("keep this draft")
	s.frames(2)
	openWorkspacePicker(s)
	if !strings.Contains(s.text("workspace-source"), root) || s.v.UI.Visible("workspace-create") {
		t.Fatal("wrong source or create action visible without confirmation", s.accessible())
	}
	s.click("workspace-isolate")
	if !s.v.UI.Visible("workspace-create") || !strings.Contains(s.text("workspace-status"), "committed HEAD") {
		t.Fatal("missing explicit creation confirmation", s.accessible())
	}
	s.v.UI.KeyDown(f.KeyEscape, false)
	s.v.UI.KeyUp(f.KeyEscape, false)
	s.wait()
	if s.v.UI.Visible("workspace-cancel") || strings.Contains(s.accessible(), "\n02\n") || s.text("draft") != "keep this draft" {
		t.Fatal("cancel changed the original session or left the picker open", s.accessible())
	}
	if git("show-ref") != originalRefs || git("worktree", "list", "--porcelain") != originalTrees || git("status", "--porcelain") != originalStatus {
		t.Fatal("opening and canceling confirmation changed Git")
	}

	openWorkspacePicker(s)
	s.click("workspace-shared")
	s.wait()
	if !strings.Contains(s.text("workspace"), root) || s.text("draft") != "" {
		t.Fatal("shared session did not open at the same workspace with a fresh draft", s.accessible())
	}
	openWorkspacePicker(s)
	clickNamedRow(t, s, existing)
	s.wait()
	if !strings.Contains(s.text("workspace"), existing) || !strings.Contains(s.text("workspace"), "review") {
		t.Fatal("registered checkout was not selected", s.accessible())
	}
	if git("show-ref") != originalRefs || git("worktree", "list", "--porcelain") != originalTrees {
		t.Fatal("sharing or choosing an existing checkout changed Git")
	}
	checkWorkspaceRunnerRoot(s, prepared, existing)
	s.click("sessions") // Return to the original tab, not the New session button.
	if s.text("draft") != "keep this draft" || !strings.Contains(s.text("workspace"), root) {
		t.Fatal("new sessions moved or replaced the original conversation", s.accessible())
	}
	openWorkspacePicker(s)
	s.click("workspace-isolate")
	s.click("workspace-create")
	s.wait()
	if !strings.HasPrefix(s.text("workspace"), "Isolated · session/") {
		t.Fatal("isolated session did not open", s.accessible())
	}
	list, err := workspace.List(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("registered worktrees = %v, want initial, existing, and one isolated", list)
	}
	var isolated workspace.Worktree
	for _, tree := range list {
		if strings.HasPrefix(tree.Branch, "session/") {
			isolated = tree
			break
		}
	}
	if !strings.Contains(s.text("workspace"), isolated.Root) || isolated.Root == "" || isolated.Head != list[0].Head {
		t.Fatalf("wrong isolated checkout: %q, %+v", s.text("workspace"), isolated)
	}
	contents, err := os.ReadFile(filepath.Join(isolated.Root, "tracked.txt"))
	if err != nil || string(contents) != "committed\n" {
		t.Fatalf("isolated checkout did not start from committed HEAD: %q, %v", contents, err)
	}
	if _, err := os.Stat(filepath.Join(isolated.Root, "untracked.txt")); !os.IsNotExist(err) {
		t.Fatalf("untracked source file reached isolated checkout: %v", err)
	}
	if git("status", "--porcelain") != originalStatus {
		t.Fatal("creating an isolated checkout changed the source's working files or index")
	}
	checkWorkspaceRunnerRoot(s, prepared, isolated.Root)
}

func TestWorkspacePickerRejectsUnavailableCheckout(t *testing.T) {
	root, git := workspacePickerRepo(t)
	existing := filepath.Join(t.TempDir(), "stale checkout")
	git("worktree", "add", "-q", "-b", "stale", "--", existing)
	s := openScreen(t, session.Launch{Root: root, ReadOnly: true})
	openWorkspacePicker(s)
	if s.v.UI.Visible("workspace-isolate") || s.v.UI.Visible("workspace-create") {
		t.Fatal("read-only launch exposed a Git mutation", s.accessible())
	}
	if err := os.Rename(existing, existing+"-moved"); err != nil {
		t.Fatal(err)
	}
	clickNamedRow(t, s, existing)
	s.wait()
	if !strings.Contains(s.text("workspace-status"), "unavailable") || !strings.Contains(s.text("workspace"), root) {
		t.Fatal("stale checkout changed the session or had no explanation", s.accessible())
	}
	s.click("workspace-shared")
	s.wait()
	if !strings.HasPrefix(s.text("workspace"), "Read only · ") {
		t.Fatal("sharing dropped the launch's read-only policy", s.accessible())
	}
}

func TestWorkspacePickerDoesNotUseGitPreviewRoot(t *testing.T) {
	root, _ := workspacePickerRepo(t)
	parent := filepath.Dir(root)
	s := openScreen(t, session.Launch{Root: parent})
	s.click("inspect-git")
	s.wait()
	clickNamedRow(t, s, "worktree  ·  "+filepath.Base(root))
	s.wait()
	openWorkspacePicker(s)
	if s.text("workspace-source") != parent || s.v.UI.Visible("workspace-isolate") || s.v.UI.Visible("workspace-choices") {
		t.Fatal("Git preview implicitly changed the session workspace options", s.accessible())
	}
	s.click("workspace-shared")
	s.wait()
	if s.text("workspace") != parent {
		t.Fatal("new session inherited the preview's root", s.accessible())
	}
}

func TestParentWorkspaceProjectChoice(t *testing.T) {
	root, git := workspacePickerRepo(t)
	parent := filepath.Dir(root)
	other := filepath.Join(t.TempDir(), "review checkout")
	git("worktree", "add", "-q", "-b", "review", "--", other)
	original := git("worktree", "list", "--porcelain")
	prepared := make(chan string, 1)
	s := openScreen(t, session.Launch{Root: parent, Prepare: func(_ context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		prepared <- root
		return nil, engine.TargetUpdate{}, errors.New("fixture stops at runner preparation")
	}})
	s.click("draft")
	s.v.UI.TextInput("parent draft")
	s.frames(2)
	openWorkspacePicker(s)
	if !s.v.UI.Visible("workspace-projects") || s.v.UI.Visible("workspace-isolate") {
		t.Fatal("missing project step", s.accessible())
	}
	pick := func() {
		t.Helper()
		clickNamedRow(t, s, filepath.Base(root))
		s.wait()
		if !strings.Contains(s.text("workspace-source"), root) || !s.v.UI.Visible("workspace-isolate") || !s.v.UI.Visible("workspace-choices") || s.text("workspace") != parent {
			t.Fatal("project did not expose its worktrees independently of the session", s.accessible())
		}
	}
	pick()
	s.click("workspace-back")
	s.wait()
	if s.text("workspace-source") != parent || !s.v.UI.Visible("workspace-projects") || s.v.UI.Visible("workspace-choices") {
		t.Fatal("back lost the parent project list", s.accessible())
	}
	pick()
	s.click("workspace-isolate")
	s.click("workspace-cancel")
	s.wait()
	if git("worktree", "list", "--porcelain") != original || s.text("draft") != "parent draft" {
		t.Fatal("cancel changed checkouts or draft")
	}
	openWorkspacePicker(s)
	pick()
	clickNamedRow(t, s, other)
	s.wait()
	checkWorkspaceRunnerRoot(s, prepared, other)
	s.click("sessions") // Return to the original tab, not the New session button.
	if s.text("workspace") != parent || s.text("draft") != "parent draft" {
		t.Fatal("original session changed", s.accessible())
	}
}

func TestParentWorkspaceStartSelectedProject(t *testing.T) {
	root, _ := workspacePickerRepo(t)
	parent := filepath.Dir(root)
	prepared := make(chan string, 1)
	s := openScreen(t, session.Launch{Root: parent, Prepare: func(_ context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		prepared <- root
		return nil, engine.TargetUpdate{}, errors.New("fixture stops at runner preparation")
	}})
	u := s.v.UI
	s.click("draft")
	u.TextInput("parent draft")
	s.frames(2)
	openWorkspacePicker(s)
	clickNamedRow(t, s, filepath.Base(root))
	s.wait()
	if !u.Visible("workspace-shared") || u.Focused() != "workspace-shared" || s.text("workspace-shared") != "Start session here" {
		t.Fatal("no primary start action for selected project", u.Focused(), s.accessible())
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	s.wait()
	if u.Visible("workspace-picker") || !strings.HasSuffix(s.text("workspace"), root) || s.text("session-count") != "02" || s.text("draft") != "" || len(prepared) != 0 {
		t.Fatal("expected a fresh session in the selected project", s.accessible())
	}
	checkWorkspaceRunnerRoot(s, prepared, root)
	s.click("sessions") // Return to the original tab, not the New session button.
	if s.text("workspace") != parent || s.text("draft") != "parent draft" {
		t.Fatal("original session changed", s.accessible())
	}
}

func TestParentWorkspaceIsolation(t *testing.T) {
	root, git := workspacePickerRepo(t)
	parent := filepath.Dir(root)
	writePickerFile(t, filepath.Join(root, "tracked.txt"), "not committed")
	s := openScreen(t, session.Launch{Root: parent})
	openWorkspacePicker(s)
	clickNamedRow(t, s, filepath.Base(root))
	s.wait()
	s.click("workspace-isolate")
	if strings.Contains(git("worktree", "list", "--porcelain"), "refs/heads/session/") {
		t.Fatal("created before confirmation")
	}
	s.click("workspace-create")
	s.wait()
	list, err := workspace.List(t.Context(), root)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected a new worktree: %v, %v", list, err)
	}
	data, err := os.ReadFile(filepath.Join(list[1].Root, "tracked.txt"))
	if err != nil || string(data) != "committed\n" || !strings.Contains(s.text("workspace"), list[1].Root) {
		t.Fatalf("wrong worktree: %q, %v, %q", data, err, s.text("workspace"))
	}
}

func TestParentWorkspaceReadOnlyAndStaleProjects(t *testing.T) {
	root, _ := workspacePickerRepo(t)
	parent := filepath.Dir(root)
	s := openScreen(t, session.Launch{Root: parent, ReadOnly: true})
	openWorkspacePicker(s)
	clickNamedRow(t, s, filepath.Base(root))
	s.wait()
	if !strings.Contains(s.text("workspace-source"), root) || s.v.UI.Visible("workspace-isolate") {
		t.Fatal("read-only source restriction lost", s.accessible())
	}
	s.click("workspace-back")
	s.wait()
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+"-moved", root); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	clickNamedRow(t, s, filepath.Base(root))
	s.wait()
	if !strings.Contains(s.text("workspace-status"), "unavailable") || s.v.UI.Visible("workspace-isolate") || !strings.HasSuffix(s.text("workspace-source"), parent) {
		t.Fatal("stale project was accepted", s.accessible())
	}
}

func openWorkspacePicker(s *screen) {
	s.t.Helper()
	s.click("workspace")
	s.wait()
	if !s.v.UI.Visible("workspace-cancel") {
		s.t.Fatal("workspace picker did not open", s.accessible())
	}
}

func checkWorkspaceRunnerRoot(s *screen, prepared <-chan string, want string) {
	s.t.Helper()
	s.click("draft")
	s.v.UI.TextInput("Check the selected workspace")
	s.frames(2)
	s.click("send")
	s.wait()
	select {
	case got := <-prepared:
		if got != want {
			s.t.Fatalf("runner workspace = %q, want %q", got, want)
		}
	default:
		s.t.Fatal("selected workspace never reached runner preparation")
	}
}

func workspacePickerRepo(t *testing.T) (string, func(...string) string) {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git not installed")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), "source")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		args = append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "core.hooksPath=" + os.DevNull}, args...)
		cmd := exec.CommandContext(t.Context(), gitPath, args...)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + home, "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fixture Git %v: %s %v", args, out, err)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	writePickerFile(t, filepath.Join(root, "tracked.txt"), "committed\n")
	git("add", "--", "tracked.txt")
	git("commit", "-qm", "base")
	return root, git
}

func writePickerFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}
