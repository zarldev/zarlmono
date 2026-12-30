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
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
)

func TestInspectAndDiff(t *testing.T) {
	root := newRepository(t)
	tracked := "東京 [1].txt"
	neighbor := "東京 1.txt"
	writeFile(t, root, tracked, "baseline\n")
	writeFile(t, root, neighbor, "neighbor baseline\n")
	git(t, root, "add", "--", tracked, neighbor)
	git(t, root, "commit", "-m", "baseline")
	writeFile(t, root, tracked, "staged line\n")
	git(t, root, "add", "--", tracked)
	writeFile(t, root, tracked, "worktree line\n")
	writeFile(t, root, neighbor, "neighbor worktree line\n")
	untracked := "new directory/untracked.txt"
	writeFile(t, root, untracked, "untracked secret\n")
	index := readFile(t, root, ".git/index")

	status := inspect(t, root)
	if status.Branch != "main" || status.Ahead != 0 || status.Behind != 0 {
		t.Fatalf("branch status = %+v, want main without divergence", status)
	}
	want := []workspace.File{
		{Path: neighbor, Unstaged: true},
		{Path: tracked, Staged: true, Unstaged: true},
		{Path: untracked, Untracked: true},
	}
	if !slices.Equal(status.Files, want) {
		t.Fatalf("files = %+v, want %+v", status.Files, want)
	}
	for _, tc := range []struct {
		name, before, after, excluded string
		staged                        bool
	}{
		{name: "staged", staged: true, before: "baseline", after: "staged line", excluded: "worktree line"},
		{name: "unstaged", before: "staged line", after: "worktree line", excluded: "neighbor worktree line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := diff(t, root, status.Files[1], tc.staged)
			if !strings.Contains(text, "-"+tc.before+"\n") || !strings.Contains(text, "+"+tc.after+"\n") || strings.Contains(text, tc.excluded) {
				t.Errorf("unexpected patch: %q", text)
			}
		})
	}
	if text := diff(t, root, status.Files[2], false); text != "" {
		t.Errorf("untracked patch = %q, want empty", text)
	}
	if text := diff(t, root, workspace.File{Path: untracked}, false); text != "" {
		t.Errorf("untracked path without a flag produced a patch: %q", text)
	}
	if !bytes.Equal(readFile(t, root, ".git/index"), index) || string(readFile(t, root, tracked)) != "worktree line\n" {
		t.Error("status or diff changed index or worktree contents")
	}
	if _, err := os.Stat(filepath.Join(root, ".git", "index.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("index.lock stat error = %v, want not exist", err)
	}
}

func TestUnbornAndRename(t *testing.T) {
	root := newRepository(t)
	source, dest := "before.txt", "after 東京.txt"
	if runtime.GOOS != "windows" {
		source = "before\tline\nbreak.txt"
	}
	writeFile(t, root, source, "initial content\n")
	git(t, root, "add", "--", source)
	status := inspect(t, root)
	want := workspace.File{Path: source, Staged: true}
	if status.Branch != "main" || !slices.Equal(status.Files, []workspace.File{want}) {
		t.Fatalf("unborn status = %+v, want main with %+v", status, want)
	}
	if text := diff(t, root, status.Files[0], true); !strings.Contains(text, "+initial content\n") {
		t.Fatalf("unborn staged patch = %q", text)
	}
	git(t, root, "commit", "-m", "initial")
	git(t, root, "mv", "--", source, dest)
	writeFile(t, root, dest, "worktree content\n")
	writeFile(t, root, source, "untracked replacement\n")
	status = inspect(t, root)
	if len(status.Files) != 2 || status.Files[0].Path != dest || !status.Files[0].Staged || !status.Files[0].Unstaged || status.Files[1] != (workspace.File{Path: source, Untracked: true}) {
		t.Fatalf("rename status = %+v, want rename with an unstaged edit and untracked original name", status.Files)
	}
	if text := diff(t, root, status.Files[0], true); !strings.Contains(text, "rename from ") || !strings.Contains(text, "rename to "+dest) {
		t.Errorf("staged rename patch = %q", text)
	}
	if text := diff(t, root, status.Files[0], false); !strings.Contains(text, "+worktree content\n") || strings.Contains(text, "untracked replacement") {
		t.Errorf("unstaged rename destination patch = %q", text)
	}
}

func TestInspectDivergenceAndDetachedWorktree(t *testing.T) {
	root := newRepository(t)
	git(t, root, "commit", "--allow-empty", "-m", "base")
	git(t, root, "switch", "-c", "tracking")
	git(t, root, "commit", "--allow-empty", "-m", "upstream only")
	git(t, root, "switch", "main")
	git(t, root, "commit", "--allow-empty", "-m", "local 1")
	git(t, root, "commit", "--allow-empty", "-m", "local 2")
	git(t, root, "branch", "--set-upstream-to=tracking", "main")
	if status := inspect(t, root); status.Branch != "main" || status.Ahead != 2 || status.Behind != 1 || len(status.Files) != 0 {
		t.Errorf("diverged status = %+v, want clean main 2 ahead, 1 behind", status)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, root, "worktree", "add", "--detach", linked, "tracking")
	if status := inspect(t, linked); status.Branch != "(detached)" || status.Ahead != 0 || status.Behind != 0 || len(status.Files) != 0 {
		t.Errorf("linked worktree status = %+v, want clean detached", status)
	}
}

func TestDiffBounded(t *testing.T) {
	root := newRepository(t)
	writeFile(t, root, "large.txt", strings.Repeat("界", 1<<16)+"\n")
	git(t, root, "add", "large.txt")
	text := diff(t, root, inspect(t, root).Files[0], true)
	if len(text) > 64<<10 || !strings.HasSuffix(text, "\n[diff truncated]\n") || !utf8.ValidString(text) || !strings.Contains(text, "+界") {
		t.Fatalf("bounded patch: len=%d valid UTF-8=%t, has truncation marker=%t, contains added line=%t",
			len(text), utf8.ValidString(text), strings.HasSuffix(text, "\n[diff truncated]\n"), strings.Contains(text, "+界"))
	}
}

func TestReadOnlyGitIgnoresExternalDrivers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell for the executable canary")
	}
	root := newRepository(t)
	writeFile(t, root, "tracked.txt", "initial\n")
	git(t, root, "add", "tracked.txt")
	git(t, root, "commit", "-m", "initial")
	writeFile(t, root, "tracked.txt", "updated, now longer\n")
	writeFile(t, root, ".gitattributes", "*.txt filter=canary=driver diff=canary\n")
	// Test fixture only: invoke a distinct marker for any executed callback.
	writeFile(t, root, "canary.sh", "#!/bin/sh\nprintf ran > \"$PWD/callback-ran\"\nexit 1\n")
	if err := os.Chmod(filepath.Join(root, "canary.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, root, "config", "core.fsmonitor", "./canary.sh")
	git(t, root, "config", "filter.canary=driver.required", "true")
	git(t, root, "config", "filter.canary=driver.clean", "./canary.sh")
	git(t, root, "config", "filter.canary=driver.process", "./canary.sh")
	git(t, root, "config", "diff.canary.command", "./canary.sh")
	git(t, root, "config", "diff.canary.textconv", "./canary.sh")
	writeFile(t, root, "external.cfg", "[core]\n\tbare = true\n\tworktree = /bogus\n")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "external.cfg"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.worktree")
	t.Setenv("GIT_CONFIG_VALUE_0", "/bogus")
	t.Setenv("GIT_DIR", filepath.Join(root, "bogus"))
	t.Setenv("GIT_EXTERNAL_DIFF", "./canary.sh")
	status := inspect(t, root)
	idx := slices.IndexFunc(status.Files, func(f workspace.File) bool { return f.Path == "tracked.txt" })
	if idx < 0 || !status.Files[idx].Unstaged {
		t.Fatalf("expected tracked unstaged edit, got %+v", status.Files)
	}
	if text := diff(t, root, status.Files[idx], false); !strings.Contains(text, "+updated, now longer\n") {
		t.Errorf("built-in diff = %q", text)
	}
	if _, err := os.Stat(filepath.Join(root, "callback-ran")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("callback marker stat = %v, want not exist", err)
	}
}

func TestInspectFailures(t *testing.T) {
	t.Run("nonrepository", func(t *testing.T) {
		if _, err := workspace.Inspect(t.Context(), t.TempDir()); !errors.Is(err, workspace.ErrNotRepository) {
			t.Errorf("Inspect(nonrepo) error = %v, want ErrNotRepository", err)
		}
	})
	t.Run("missing Git", func(t *testing.T) {
		root := newRepository(t)
		t.Setenv("PATH", t.TempDir())
		if _, err := workspace.Inspect(t.Context(), root); !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("Inspect without Git error = %v, want exec.ErrNotFound", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := workspace.Inspect(ctx, t.TempDir()); !errors.Is(err, context.Canceled) {
			t.Errorf("Inspect canceled error = %v, want context.Canceled", err)
		}
		if _, err := workspace.Diff(ctx, t.TempDir(), workspace.File{Path: "tracked"}, false); !errors.Is(err, context.Canceled) {
			t.Errorf("Diff canceled error = %v, want context.Canceled", err)
		}
	})
	t.Run("running command canceled", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("uses a POSIX shell for the Git process fixture")
		}
		root := newRepository(t)
		bin := t.TempDir()
		writeFile(t, bin, "git", "#!/bin/sh\nexec /bin/sleep 30\n")
		if err := os.Chmod(filepath.Join(bin, "git"), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if _, err := workspace.Inspect(ctx, root); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Inspect canceled while running error = %v, want context.DeadlineExceeded", err)
		}
	})
}

func TestDiffRejectsInvalidPaths(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{name: "empty"},
		{name: "absolute", path: filepath.Join(t.TempDir(), "file")},
		{name: "parent", path: "../file"},
		{name: "whole worktree", path: "."},
		{name: "embedded NUL", path: "file\x00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, err := workspace.Diff(t.Context(), t.TempDir(), workspace.File{Path: tc.path}, true)
			if !errors.Is(err, workspace.ErrInvalidPath) || text != "" {
				t.Errorf("Diff(%q) = %q, %v; want empty patch and ErrInvalidPath", tc.path, text, err)
			}
		})
	}
}

func newRepository(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("Git executable is not installed")
	} else if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	git(t, root, "init", "--initial-branch=main", "--template=")
	return root
}

func git(t *testing.T, root string, args ...string) {
	t.Helper()
	options := []string{"-c", "user.name=Workspace Test", "-c", "user.email=workspace@example.invalid",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}
	cmd := exec.CommandContext(t.Context(), "git", append(options, args...)...)
	cmd.Dir = root
	cmd.Env = []string{"LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func writeFile(t *testing.T, root, name, text string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, root, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func inspect(t *testing.T, root string) workspace.Status {
	t.Helper()
	status, err := workspace.Inspect(t.Context(), root)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	return status
}

func diff(t *testing.T, root string, file workspace.File, staged bool) string {
	t.Helper()
	text, err := workspace.Diff(t.Context(), root, file, staged)
	if err != nil {
		t.Fatalf("Diff(%q, staged=%t): %v", file.Path, staged, err)
	}
	return text
}
