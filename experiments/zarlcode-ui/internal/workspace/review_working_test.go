package workspace_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/workspace"
)

func TestReviewIntegratesAndRemovesCleanWorktree(t *testing.T) {
	m := newReviewedWorktree(t)
	review := compareWorktree(t, m)
	if !review.CanIntegrate || review.CanRemove || !strings.Contains(review.Diff, "+session update") {
		t.Fatalf("unexpected review before integration: %+v", review)
	}
	if err := workspace.Integrate(t.Context(), m, m.Base); err == nil {
		t.Fatal("Integrate accepted a stale reviewed HEAD")
	}
	if got := gitValue(t, m.Source, "rev-parse", "HEAD"); got != m.Base {
		t.Fatalf("source HEAD after stale confirmation = %s, want %s", got, m.Base)
	}
	if err := workspace.Integrate(t.Context(), m, review.Head); err != nil {
		t.Fatalf("Integrate: %v", err)
	}
	if got := string(readFile(t, m.Source, "sub dir/file.txt")); got != "session update\n" {
		t.Fatalf("integrated contents = %q", got)
	}
	review = compareWorktree(t, m)
	if review.CanIntegrate || !review.CanRemove {
		t.Fatalf("unexpected review after integration: %+v", review)
	}
	if err := workspace.Remove(t.Context(), m, review.Head); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Lstat(m.Root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("worktree still present or cannot be checked: %v", err)
	}
	if got := gitValue(t, m.Source, "rev-parse", "refs/heads/"+m.Branch); got != review.Head {
		t.Fatalf("retained branch = %s, want %s", got, review.Head)
	}
}

func TestReviewRemovalRechecksManagedWorktree(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*testing.T, workspace.Managed) string
	}{
		{
			name: "ignored file", reason: "contains ignored paths",
			change: func(t *testing.T, m workspace.Managed) string {
				writeFile(t, m.Root, "sub dir/private.cache", "preserve me\n")
				return "sub dir/private.cache"
			},
		},
		{
			name: "untracked file", reason: "has uncommitted changes",
			change: func(t *testing.T, m workspace.Managed) string {
				name := "sub dir/untracked file"
				if runtime.GOOS != "windows" {
					name += "\nwith\twhitespace"
				}
				writeFile(t, m.Root, name, "preserve me\n")
				return name
			},
		},
		{
			name: "empty directory", reason: "contains untracked or special filesystem entries",
			change: func(t *testing.T, m workspace.Managed) string {
				name := "sub dir/empty directory"
				if err := os.Mkdir(filepath.Join(m.Root, name), 0o700); err != nil {
					t.Fatal(err)
				}
				return name
			},
		},
		{
			name: "assume unchanged", reason: "index protection flags",
			change: func(t *testing.T, m workspace.Managed) string {
				git(t, m.Root, "update-index", "--assume-unchanged", "--", "sub dir/file.txt")
				writeFile(t, m.Root, "sub dir/file.txt", "preserve me\n")
				return "sub dir/file.txt"
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newReviewedWorktree(t)
			head := compareWorktree(t, m).Head
			if err := workspace.Integrate(t.Context(), m, head); err != nil {
				t.Fatalf("Integrate: %v", err)
			}
			if review := compareWorktree(t, m); !review.CanRemove {
				t.Fatalf("expected removal to be initially available: %+v", review)
			}
			name := tc.change(t, m)
			if err := workspace.Remove(t.Context(), m, head); err == nil {
				t.Fatal("Remove accepted a no-longer-safe worktree")
			}
			if _, err := os.Lstat(filepath.Join(m.Root, name)); err != nil {
				t.Fatalf("entry %q was not preserved: %v", name, err)
			}
			if review := compareWorktree(t, m); review.CanRemove || !strings.Contains(review.Summary, tc.reason) {
				t.Fatalf("unexpected removal review: %+v", review)
			}
		})
	}
}

func TestReviewBlocksIntegrationOnSourceOperationAndProtection(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*testing.T, workspace.Managed)
	}{
		{
			name: "in-progress operation", reason: "another Git operation is in progress",
			change: func(t *testing.T, m workspace.Managed) {
				writeFile(t, m.Source, ".git/CHERRY_PICK_HEAD", m.Base+"\n")
			},
		},
		{
			name: "skip worktree", reason: "index protection flags",
			change: func(t *testing.T, m workspace.Managed) {
				git(t, m.Source, "update-index", "--skip-worktree", "--", "sub dir/file.txt")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newReviewedWorktree(t)
			head := compareWorktree(t, m).Head
			tc.change(t, m)
			if err := workspace.Integrate(t.Context(), m, head); err == nil {
				t.Fatal("Integrate accepted an unsafe source checkout")
			}
			if got := gitValue(t, m.Source, "rev-parse", "HEAD"); got != m.Base {
				t.Fatalf("source HEAD = %s, want %s", got, m.Base)
			}
			if review := compareWorktree(t, m); review.CanIntegrate || !strings.Contains(review.Summary, tc.reason) {
				t.Fatalf("unexpected integration review: %+v", review)
			}
		})
	}
}

func TestReviewBlocksGitlinksAndTheirStagedDeletion(t *testing.T) {
	m := newReviewedWorktree(t)
	git(t, m.Root, "update-index", "--add", "--cacheinfo", "160000,"+m.Base+",module")
	git(t, m.Root, "commit", "-m", "add gitlink")
	review := compareWorktree(t, m)
	if review.CanIntegrate || review.CanRemove || !strings.Contains(review.Summary, "submodules") {
		t.Fatalf("unexpected review with gitlink: %+v", review)
	}
	git(t, m.Root, "update-index", "--force-remove", "--", "module")
	review = compareWorktree(t, m)
	if review.CanIntegrate || review.CanRemove || !strings.Contains(review.Summary, "managed worktree has uncommitted changes") {
		t.Fatalf("unexpected review with staged gitlink deletion: %+v", review)
	}
	if err := workspace.Integrate(t.Context(), m, review.Head); err == nil {
		t.Fatal("Integrate accepted a staged gitlink deletion")
	}
}

func TestReviewRejectsInvalidWorktreeBacklink(t *testing.T) {
	m := newReviewedWorktree(t)
	head := compareWorktree(t, m).Head
	if err := workspace.Integrate(t.Context(), m, head); err != nil {
		t.Fatalf("Integrate: %v", err)
	}
	gitDir := gitValue(t, m.Root, "rev-parse", "--absolute-git-dir")
	writeFile(t, gitDir, "gitdir", filepath.Join(m.Source, ".git")+"\n")
	if _, err := workspace.Compare(t.Context(), m); err == nil {
		t.Fatal("Compare accepted a backlink to a different checkout")
	}
	if err := workspace.Remove(t.Context(), m, head); err == nil {
		t.Fatal("Remove accepted a backlink to a different checkout")
	}
	if _, err := os.Lstat(m.Root); err != nil {
		t.Fatalf("managed worktree was not preserved: %v", err)
	}
	writeFile(t, gitDir, "gitdir", strings.Repeat("x", 64<<10))
	if _, err := workspace.Compare(t.Context(), m); !errors.Is(err, workspace.ErrOutputLimit) {
		t.Fatalf("Compare with oversized backlink error = %v, want ErrOutputLimit", err)
	}
}

func newReviewedWorktree(t *testing.T) workspace.Managed {
	t.Helper()
	managedConfig(t)
	source := newRepository(t)
	writeFile(t, source, ".gitignore", "*.cache\n")
	writeFile(t, source, "sub dir/file.txt", "original\n")
	git(t, source, "add", ".")
	git(t, source, "commit", "-m", "base")
	m, err := workspace.Create(t.Context(), source)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	writeFile(t, m.Root, "sub dir/file.txt", "session update\n")
	git(t, m.Root, "commit", "-am", "session update")
	return m
}

func compareWorktree(t *testing.T, m workspace.Managed) workspace.Review {
	t.Helper()
	review, err := workspace.Compare(t.Context(), m)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	return review
}
