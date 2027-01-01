package workspace

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Worktree describes a Git-registered checkout. Branch is a short local name
// or empty when detached or bare. Head is Git's object ID, zero for an unborn
// HEAD, or empty for a bare repository.
type Worktree struct {
	Root, Branch, Head string
	Locked, Prunable   bool
}

// Managed describes a new session checkout and its originating worktree. Base
// is the original HEAD commit; Branch and BaseBranch are short local names.
// BaseBranch is empty if the source HEAD was detached. Both paths are absolute.
type Managed struct {
	Root, Branch, Source, Base, BaseBranch string
}

// List returns the worktrees registered with the Git repository at root, with
// the selected worktree first and the others sorted by path.
func List(ctx context.Context, root string) ([]Worktree, error) {
	repo, err := openRepository(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("list Git worktrees: %w", err)
	}
	worktrees, err := repo.listWorktrees(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Git worktrees: %w", err)
	}
	return worktrees, nil
}

func (r repository) listWorktrees(ctx context.Context) ([]Worktree, error) {
	out, exceeded, err := r.run(ctx, statusLimit, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	if exceeded {
		return nil, ErrOutputLimit
	}
	worktrees, err := parseWorktrees(ctx, string(out))
	if err != nil {
		return nil, err
	}
	selected := slices.IndexFunc(worktrees, func(w Worktree) bool { return sameWorktreePath(r.root, w.Root) })
	if selected < 0 {
		physicalRoot, err := filepath.EvalSymlinks(r.root)
		if err != nil {
			return nil, fmt.Errorf("resolve selected worktree: %w", err)
		}
		selected = slices.IndexFunc(worktrees, func(w Worktree) bool { return sameWorktreePath(physicalRoot, w.Root) })
	}
	if selected < 0 {
		return nil, fmt.Errorf("locate selected Git worktree: %w", ErrNotRepository)
	}
	worktrees[0], worktrees[selected] = worktrees[selected], worktrees[0]
	slices.SortFunc(worktrees[1:], func(a, b Worktree) int { return cmp.Compare(a.Root, b.Root) })
	return worktrees, nil
}

func sameWorktreePath(a, b string) bool {
	if a == b {
		return true
	}
	rel, err := filepath.Rel(a, b)
	return err == nil && rel == "."
}

func parseWorktrees(ctx context.Context, out string) ([]Worktree, error) {
	var worktrees []Worktree
	var current Worktree
	for out != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var record string
		var ok bool
		record, out, ok = strings.Cut(out, "\x00")
		if !ok {
			return nil, errors.New("incomplete Git worktree record")
		}
		key, value, _ := strings.Cut(record, " ")
		switch {
		case current.Root == "":
			if key != "worktree" || !filepath.IsAbs(value) {
				return nil, errors.New("invalid Git worktree root")
			}
			current.Root = filepath.Clean(value)
		case record == "":
			worktrees = append(worktrees, current)
			current = Worktree{}
		case key == "HEAD":
			current.Head = value
		case key == "branch":
			if branch, ok := strings.CutPrefix(value, "refs/heads/"); ok {
				current.Branch = branch
			}
		case key == "locked":
			current.Locked = true
		case key == "prunable":
			current.Prunable = true
		}
	}
	if current.Root != "" {
		return nil, errors.New("incomplete Git worktree list")
	}
	return worktrees, nil
}

// Create checks out a new session branch at the committed HEAD of a trusted
// local worktree. The checkout is under the user's config directory; source
// files and index are left untouched. The caller owns successful creations.
// If Git is interrupted, it may leave the new branch or worktree metadata;
// Create does not force-remove either.
func Create(ctx context.Context, root string) (Managed, error) {
	repo, err := openRepository(ctx, root)
	if err != nil {
		return Managed{}, fmt.Errorf("create session worktree: %w", err)
	}
	worktrees, err := repo.listWorktrees(ctx)
	if err != nil {
		return Managed{}, fmt.Errorf("find source worktree: %w", err)
	}
	source := worktrees[0]
	if strings.Trim(source.Head, "0") == "" {
		return Managed{}, errors.New("create session worktree: source has no HEAD commit")
	}
	dir, err := managedDirectory(source.Root)
	if err != nil {
		return Managed{}, fmt.Errorf("locate session worktree storage: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Managed{}, fmt.Errorf("create session worktree: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Managed{}, fmt.Errorf("create session worktree storage: %w", err)
	}
	id := rand.Text()
	managed := Managed{
		Root: filepath.Join(dir, id), Branch: "session/" + id,
		Source: source.Root, Base: source.Head, BaseBranch: source.Branch,
	}
	if err := os.Mkdir(managed.Root, 0o700); err != nil {
		return Managed{}, fmt.Errorf("reserve session worktree directory: %w", err)
	}
	_, exceeded, err := repo.run(ctx, statusLimit, "-c", "submodule.recurse=false", "-c", "maintenance.auto=false",
		"worktree", "add", "--quiet", "--no-track", "-b", managed.Branch, "--", managed.Root, managed.Base)
	if err == nil && exceeded {
		err = ErrOutputLimit
	}
	if err != nil {
		// Remove only the empty reservation. Leave any checkout, refs or Git
		// metadata alone if Git populated them before failing or being killed.
		_ = os.Remove(managed.Root)
		return Managed{}, fmt.Errorf("add Git worktree %q on %s: %w", managed.Root, managed.Branch, err)
	}
	return managed, nil
}

func managedDirectory(source string) (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(config) {
		return "", errors.New("user config directory is not absolute")
	}
	dir, err := resolveWorktreeStorage(filepath.Join(config, "zarlcode-desktop", "worktrees"))
	if err != nil {
		return "", err
	}
	physicalSource, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", fmt.Errorf("resolve source worktree: %w", err)
	}
	if rel, err := filepath.Rel(physicalSource, dir); err == nil && filepath.IsLocal(rel) {
		return "", errors.New("session worktree storage is inside the source worktree")
	}
	return dir, nil
}

// Resolve an uncreated path using the nearest existing ancestor so a config
// symlink into the source cannot bypass the nesting check.
func resolveWorktreeStorage(path string) (string, error) {
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(path)
	}
	parentPath := filepath.Dir(path)
	if parentPath == path {
		return "", fmt.Errorf("resolve session worktree storage %q: %w", path, fs.ErrNotExist)
	}
	parent, err := resolveWorktreeStorage(parentPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}
