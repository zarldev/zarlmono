package workspace_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
)

func TestListWorktrees(t *testing.T) {
	root := newRepository(t)
	git(t, root, "commit", "--allow-empty", "-m", "initial")
	head := gitValue(t, root, "rev-parse", "HEAD")
	parent := t.TempDir()
	name := "a detached worktree"
	if runtime.GOOS != "windows" {
		name = "a detached\nworktree\t東京"
	}
	detached := filepath.Join(parent, name)
	git(t, root, "worktree", "add", "--detach", detached, head)
	git(t, root, "worktree", "lock", "--reason", "reason with\na newline", detached)
	selected := filepath.Join(parent, "z selected")
	git(t, root, "worktree", "add", "-b", "users/selected", selected, head)
	missing := filepath.Join(parent, "b missing")
	git(t, root, "worktree", "add", "-b", "missing", missing, head)
	if err := os.Rename(missing, filepath.Join(parent, "moved")); err != nil {
		t.Fatal(err)
	}

	wantSelected := workspace.Worktree{Root: physicalPath(t, selected), Branch: "users/selected", Head: head}
	wantOthers := []workspace.Worktree{
		{Root: physicalPath(t, root), Branch: "main", Head: head},
		{Root: filepath.Join(physicalPath(t, parent), name), Head: head, Locked: true},
		{Root: filepath.Join(physicalPath(t, parent), "b missing"), Branch: "missing", Head: head, Prunable: true},
	}
	slices.SortFunc(wantOthers, func(a, b workspace.Worktree) int { return strings.Compare(a.Root, b.Root) })
	want := append([]workspace.Worktree{wantSelected}, wantOthers...)
	got, err := workspace.List(t.Context(), selected)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("List(%q) = %+v, %v; want %+v", selected, got, err, want)
	}
}

func TestCreateWorktreeFromDirtyLinkedSource(t *testing.T) {
	config := managedConfig(t)
	main := newRepository(t)
	git(t, main, "commit", "--allow-empty", "-m", "initial")
	source := filepath.Join(t.TempDir(), "linked source")
	git(t, main, "worktree", "add", "-b", "users/source", source)
	writeFile(t, source, ".gitattributes", "tracked.txt filter=tripwire\n")
	writeFile(t, source, "tracked.txt", "committed bytes\n")
	git(t, source, "add", ".")
	git(t, source, "commit", "-m", "source head")
	head := gitValue(t, source, "rev-parse", "HEAD")
	writeFile(t, source, "tracked.txt", "staged bytes\n")
	git(t, source, "add", "tracked.txt")
	writeFile(t, source, "tracked.txt", "unstaged bytes\n")
	writeFile(t, source, "untracked.txt", "untracked bytes\n")
	indexPath := gitValue(t, source, "rev-parse", "--path-format=absolute", "--git-path", "index")
	index := readFile(t, filepath.Dir(indexPath), filepath.Base(indexPath))
	git(t, source, "config", "filter.tripwire.required", "true")
	git(t, source, "config", "filter.tripwire.smudge", "exit 1")
	git(t, source, "config", "filter.tripwire.clean", "exit 1")
	if runtime.GOOS != "windows" {
		hooks := t.TempDir()
		writeFile(t, hooks, "post-checkout", "#!/bin/sh\nexit 1\n")
		if err := os.Chmod(filepath.Join(hooks, "post-checkout"), 0o700); err != nil {
			t.Fatal(err)
		}
		git(t, source, "config", "core.hooksPath", hooks)
	}

	var previous workspace.Managed
	for range 2 {
		got, err := workspace.Create(t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}
		if got.Source != physicalPath(t, source) || got.Base != head || got.BaseBranch != "users/source" {
			t.Errorf("Create source = %+v; want %q at %s on users/source", got, source, head)
		}
		if filepath.Dir(got.Root) != filepath.Join(physicalPath(t, config), "zarlcode-desktop", "worktrees") || !strings.HasPrefix(got.Branch, "session/") {
			t.Errorf("Create destination = %+v; want the managed storage directory and session branch", got)
		}
		if got.Root == previous.Root || got.Branch == previous.Branch {
			t.Errorf("Create reused a destination: %+v", got)
		}
		previous = got
		if actual := gitValue(t, got.Root, "symbolic-ref", "--short", "HEAD"); actual != got.Branch {
			t.Errorf("new branch = %q; want %q", actual, got.Branch)
		}
		if actual := gitValue(t, got.Root, "rev-parse", "HEAD"); actual != head {
			t.Errorf("new HEAD = %q; want %q", actual, head)
		}
		if actual := string(readFile(t, got.Root, "tracked.txt")); actual != "committed bytes\n" {
			t.Errorf("new worktree tracked file = %q; want committed bytes", actual)
		}
		if _, err := os.Stat(filepath.Join(got.Root, "untracked.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("untracked file in session stat error = %v; want not exist", err)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(got.Root)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Errorf("session directory has shared permissions: %v", info.Mode())
			}
		}
	}
	if actual := gitValue(t, source, "symbolic-ref", "--short", "HEAD"); actual != "users/source" {
		t.Errorf("source branch changed to %q", actual)
	}
	if actual := gitValue(t, source, "rev-parse", "HEAD"); actual != head {
		t.Errorf("source HEAD changed to %q", actual)
	}
	if !bytes.Equal(readFile(t, filepath.Dir(indexPath), filepath.Base(indexPath)), index) {
		t.Error("source index changed")
	}
	if string(readFile(t, source, "tracked.txt")) != "unstaged bytes\n" || string(readFile(t, source, "untracked.txt")) != "untracked bytes\n" {
		t.Error("source worktree files changed")
	}
}

func TestCreateFromDetachedHead(t *testing.T) {
	managedConfig(t)
	root := newRepository(t)
	git(t, root, "commit", "--allow-empty", "-m", "initial")
	git(t, root, "switch", "--detach")
	head := gitValue(t, root, "rev-parse", "HEAD")
	got, err := workspace.Create(t.Context(), root)
	if err != nil || got.Base != head || got.BaseBranch != "" {
		t.Fatalf("Create from detached HEAD = %+v, %v; want base %q without a branch", got, err, head)
	}
}

func TestCreateRejectsUnbornOrCanceled(t *testing.T) {
	config := managedConfig(t)
	root := newRepository(t)
	if got, err := workspace.Create(t.Context(), root); err == nil || got != (workspace.Managed{}) {
		t.Errorf("Create from unborn HEAD = %+v, %v; want error and no checkout", got, err)
	}
	git(t, root, "commit", "--allow-empty", "-m", "initial")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := workspace.Create(ctx, root); !errors.Is(err, context.Canceled) || got != (workspace.Managed{}) {
		t.Errorf("Create with canceled context = %+v, %v; want context.Canceled and no checkout", got, err)
	}
	if got, err := workspace.List(ctx, root); !errors.Is(err, context.Canceled) || got != nil {
		t.Errorf("List with canceled context = %+v, %v; want context.Canceled and no worktrees", got, err)
	}
	if _, err := os.Stat(filepath.Join(config, "zarlcode-desktop")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("session directory stat error = %v; want not exist", err)
	}
	if branches := gitValue(t, root, "branch", "--list", "session/*"); branches != "" {
		t.Errorf("unexpected branches: %q", branches)
	}
}

func TestCreateRejectsStorageInsideSource(t *testing.T) {
	for _, name := range []string{"direct", "via symlink"} {
		t.Run(name, func(t *testing.T) {
			root := newRepository(t)
			git(t, root, "commit", "--allow-empty", "-m", "initial")
			config := filepath.Join(root, "not created")
			configEnv := config
			if name == "via symlink" {
				link := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(root, link); err != nil {
					t.Skipf("symlink: %v", err)
				}
				configEnv = filepath.Join(link, "not created")
			}
			setManagedConfig(t, configEnv)
			got, err := workspace.Create(t.Context(), root)
			if err == nil || got != (workspace.Managed{}) {
				t.Errorf("Create with nested storage = %+v, %v; want error and no checkout", got, err)
			}
			if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("nested config stat error = %v; want not exist", err)
			}
			if branches := gitValue(t, root, "branch", "--list", "session/*"); branches != "" {
				t.Errorf("unexpected branches: %q", branches)
			}
		})
	}
}

func managedConfig(t *testing.T) string {
	t.Helper()
	return setManagedConfig(t, t.TempDir())
}

func setManagedConfig(t *testing.T, config string) string {
	t.Helper()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", config)
	case "darwin", "ios":
		t.Setenv("HOME", config)
		config = filepath.Join(config, "Library", "Application Support")
	case "plan9":
		t.Setenv("home", config)
		config = filepath.Join(config, "lib")
	default:
		t.Setenv("XDG_CONFIG_HOME", config)
	}
	return config
}

func physicalPath(t *testing.T, path string) string {
	t.Helper()
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return physical
}

func gitValue(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = root
	cmd.Env = []string{"LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}
