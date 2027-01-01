package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	snapshotFileLimit = 1024
	snapshotByteLimit = 32 << 20
)

type snapshotChange struct {
	name   string
	remove bool
	before fs.FileInfo
	data   []byte
}

// Snapshot imports worktree contents into the clean linked worktree returned by
// Create. With tracked enabled it includes the current on-disk contents of
// changed tracked paths (not their staged versions) and tracked deletions.
// Untracked input, if nonempty, selects a literal relative file or directory;
// only its nonignored untracked files are eligible. Git metadata, common
// credential paths, symlinks, and special files are not imported. Submodule
// changes are not inspected. The import is limited to 1024 paths and 32 MiB.
//
// Snapshot does not commit, stage, change the source, or run hooks. It preserves
// existing destination permission bits and creates new files with mode 0600
// (subject to umask). Call before giving other writers access to the destination.
// The returned count is the number of files written or removed, even on error;
// an I/O error or cancellation during application can leave a partial import.
func Snapshot(ctx context.Context, m Managed, tracked bool, untracked string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !tracked && untracked == "" {
		return 0, nil
	}
	if untracked != "" && !snapshotPath(untracked) {
		return 0, fmt.Errorf("select untracked import: %w", ErrInvalidPath)
	}

	source, err := snapshotRepository(ctx, m.Source, false)
	if err != nil {
		return 0, fmt.Errorf("open snapshot source: %w", err)
	}
	destination, err := snapshotRepository(ctx, m.Root, true)
	if err != nil {
		return 0, fmt.Errorf("open snapshot destination: %w", err)
	}
	if err := verifySnapshotPair(ctx, source, destination, m); err != nil {
		return 0, fmt.Errorf("validate snapshot worktrees: %w", err)
	}
	src, err := os.OpenRoot(source.root)
	if err != nil {
		return 0, fmt.Errorf("open snapshot source files: %w", err)
	}
	defer src.Close()
	dst, err := os.OpenRoot(destination.root)
	if err != nil {
		return 0, fmt.Errorf("open snapshot destination files: %w", err)
	}
	defer dst.Close()

	selection, err := snapshotSelection(ctx, source, src, tracked, untracked)
	if err != nil {
		return 0, fmt.Errorf("select snapshot files: %w", err)
	}
	if len(selection) == 0 {
		return 0, nil
	}
	baseline, err := snapshotBaseline(ctx, destination, selection)
	if err != nil {
		return 0, fmt.Errorf("inspect snapshot baseline: %w", err)
	}
	changes, err := prepareSnapshot(ctx, src, dst, selection, baseline)
	if err != nil {
		return 0, fmt.Errorf("prepare snapshot: %w", err)
	}
	// Check both HEADs and destination cleanliness after reading the data and
	// before the first write. No Git commands run after importing file contents.
	if err := verifySnapshotHead(ctx, source, m.BaseBranch, m.Base); err != nil {
		return 0, fmt.Errorf("recheck snapshot source: %w", err)
	}
	status, err := snapshotStatus(ctx, destination, "all")
	if err != nil {
		return 0, fmt.Errorf("inspect snapshot destination: %w", err)
	}
	if len(status.Files) != 0 {
		return 0, errors.New("snapshot destination is not clean")
	}
	if err := verifySnapshotHead(ctx, destination, m.Branch, m.Base); err != nil {
		return 0, fmt.Errorf("recheck snapshot destination: %w", err)
	}
	for i, change := range changes {
		if err := ctx.Err(); err != nil {
			return i, err
		}
		if err := change.apply(dst); err != nil {
			return i, fmt.Errorf("apply snapshot path %q: %w", change.name, err)
		}
	}
	return len(changes), nil
}

func snapshotRepository(ctx context.Context, name string, linked bool) (repository, error) {
	if !filepath.IsAbs(name) {
		return repository{}, ErrNotRepository
	}
	info, err := os.Lstat(name)
	if err != nil {
		return repository{}, err
	}
	if !info.IsDir() {
		return repository{}, ErrNotRepository
	}
	// Canonicalize ancestors (for example, /var on macOS), but reject a link
	// in place of the worktree root itself or its .git marker.
	root, err := filepath.EvalSymlinks(name)
	if err != nil {
		return repository{}, err
	}
	marker, err := os.Lstat(filepath.Join(root, ".git"))
	if err != nil {
		return repository{}, err
	}
	if !marker.Mode().IsRegular() && (linked || !marker.IsDir()) {
		return repository{}, ErrNotRepository
	}
	return openRepository(ctx, root)
}

func verifySnapshotPair(ctx context.Context, source, destination repository, m Managed) error {
	dir, err := managedDirectory(source.root)
	if err != nil {
		return err
	}
	id := filepath.Base(destination.root)
	if !sameWorktreePath(filepath.Dir(destination.root), dir) || m.Branch != "session/"+id || m.Base == "" {
		return errors.New("snapshot destination is not a managed worktree")
	}
	args := []string{"rev-parse", "--path-format=absolute", "--git-common-dir"}
	srcCommon, err := snapshotGit(ctx, source, args...)
	if err != nil {
		return err
	}
	dstCommon, err := snapshotGit(ctx, destination, args...)
	if err != nil {
		return err
	}
	if srcCommon != dstCommon {
		return errors.New("snapshot worktrees belong to different repositories")
	}
	worktrees, err := source.listWorktrees(ctx)
	if err != nil {
		return err
	}
	original := worktrees[0]
	if !sameWorktreePath(original.Root, source.root) || original.Head != m.Base || original.Branch != m.BaseBranch {
		return errors.New("snapshot source no longer matches the starting HEAD")
	}
	for _, w := range worktrees[1:] {
		if sameWorktreePath(w.Root, destination.root) && w.Head == m.Base && w.Branch == m.Branch && !w.Prunable && !w.Locked {
			return verifySnapshotHead(ctx, destination, m.Branch, m.Base)
		}
	}
	return errors.New("snapshot destination is not the registered worktree at the expected base")
}

func verifySnapshotHead(ctx context.Context, repo repository, branch, base string) error {
	oid, err := snapshotGit(ctx, repo, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	if oid != base+"\n" {
		return errors.New("snapshot HEAD no longer matches the starting commit")
	}
	ref, err := snapshotGit(ctx, repo, "rev-parse", "--symbolic-full-name", "HEAD")
	if err != nil {
		return err
	}
	want := "refs/heads/" + branch
	if branch == "" || branch == "(detached)" {
		want = "HEAD"
	}
	if ref != want+"\n" {
		return errors.New("snapshot branch no longer matches the starting branch")
	}
	return nil
}

func snapshotGit(ctx context.Context, repo repository, args ...string) (string, error) {
	out, exceeded, err := repo.run(ctx, statusLimit, args...)
	if exceeded {
		return "", ErrOutputLimit
	}
	return string(out), err
}

func snapshotStatus(ctx context.Context, repo repository, untracked string, paths ...string) (Status, error) {
	// Disabling rename detection yields independent delete/add entries and
	// avoids classifying a detected copy as a deletion of the original.
	args := []string{"status", "--porcelain=v2", "-z", "--branch", "--no-ahead-behind", "--no-renames",
		"--ignore-submodules=all", "--untracked-files=" + untracked, "--"}
	out, err := snapshotGit(ctx, repo, append(args, paths...)...)
	if err != nil {
		return Status{}, err
	}
	return parseStatus(ctx, out)
}

// snapshotSelection maps each selected name to whether its worktree copy is to
// be removed. A staged deletion may have a recreated (even ignored) file at
// the same path, which is not imported unless explicitly selected as untracked.
func snapshotSelection(ctx context.Context, repo repository, root *os.Root, tracked bool, untracked string) (map[string]bool, error) {
	selection := make(map[string]bool)
	if tracked {
		status, err := snapshotStatus(ctx, repo, "no")
		if err != nil {
			return nil, err
		}
		if len(status.Files) > snapshotFileLimit {
			return nil, ErrOutputLimit
		}
		for _, file := range status.Files {
			selection[file.Path] = false
		}
		deleted, err := snapshotGit(ctx, repo, "diff", "--cached", "--name-only", "--diff-filter=D", "--no-renames",
			"--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "-z", "HEAD", "--")
		if err != nil {
			return nil, err
		}
		for name := range strings.SplitSeq(deleted, "\x00") {
			if _, ok := selection[name]; ok {
				selection[name] = true
			}
		}
	}
	if untracked != "" {
		info, err := snapshotPathInfo(root, untracked)
		if err != nil {
			return nil, err
		}
		if info == nil || (!info.Mode().IsRegular() && !info.IsDir()) {
			return nil, ErrInvalidPath
		}
		status, err := snapshotStatus(ctx, repo, "all", untracked)
		if err != nil {
			return nil, err
		}
		found := false
		for _, file := range status.Files {
			if !file.Untracked {
				continue
			}
			if file.Path != untracked && (!info.IsDir() || !strings.HasPrefix(file.Path, untracked+"/")) {
				return nil, ErrInvalidPath
			}
			selection[file.Path] = false
			found = true
			if len(selection) > snapshotFileLimit {
				return nil, ErrOutputLimit
			}
		}
		if !found {
			return nil, errors.New("selection has no nonignored untracked files")
		}
	}
	return selection, nil
}

// snapshotBaseline identifies existing HEAD files so an ignored destination
// file cannot be mistaken for one that may be overwritten or removed.
func snapshotBaseline(ctx context.Context, repo repository, selected map[string]bool) (map[string]string, error) {
	out, err := snapshotGit(ctx, repo, "ls-tree", "-r", "-z", "HEAD")
	if err != nil {
		return nil, err
	}
	modes := make(map[string]string)
	for entry := range strings.SplitSeq(out, "\x00") {
		if entry == "" {
			continue
		}
		header, name, ok := strings.Cut(entry, "\t")
		mode, _, modeOK := strings.Cut(header, " ")
		if !ok || !modeOK {
			return nil, errors.New("invalid Git tree record")
		}
		if _, selected := selected[name]; selected {
			modes[name] = mode
		}
	}
	return modes, nil
}

func prepareSnapshot(ctx context.Context, src, dst *os.Root, selection map[string]bool, baseline map[string]string) ([]snapshotChange, error) {
	names := make([]string, 0, len(selection))
	for name := range selection {
		names = append(names, name)
	}
	slices.Sort(names)
	changes := make([]snapshotChange, 0, len(names))
	remaining := int64(snapshotByteLimit)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !snapshotPath(name) {
			return nil, fmt.Errorf("snapshot path %q: %w", name, ErrInvalidPath)
		}
		before, err := snapshotPathInfo(dst, name)
		if err != nil {
			return nil, fmt.Errorf("inspect snapshot destination path %q: %w", name, err)
		}
		mode := baseline[name]
		if (mode != "" && mode != "100644" && mode != "100755") ||
			(before != nil && (mode == "" || !before.Mode().IsRegular())) {
			return nil, fmt.Errorf("unsafe snapshot destination path %q: %w", name, ErrInvalidPath)
		}
		change := snapshotChange{name: name, before: before, remove: selection[name]}
		if !change.remove {
			info, err := snapshotPathInfo(src, name)
			if err != nil {
				return nil, fmt.Errorf("inspect snapshot source path %q: %w", name, err)
			}
			if info == nil {
				change.remove = true
			} else {
				change.data, err = readSnapshotFile(src, name, info, remaining)
				if err != nil {
					return nil, fmt.Errorf("read snapshot path %q: %w", name, err)
				}
				remaining -= int64(len(change.data))
			}
		}
		if !change.remove || before != nil {
			changes = append(changes, change)
		}
	}
	return changes, nil
}

func snapshotPath(name string) bool {
	if !validPath(name) || strings.ContainsAny(name, "\\:") {
		return false
	}
	for part := range strings.SplitSeq(strings.ToLower(name), "/") {
		if part != strings.TrimRight(part, ". ") {
			return false
		}
		switch part {
		case ".git", ".git-credentials", ".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", "gcloud",
			".env", ".netrc", "_netrc", ".npmrc", ".pypirc", "credentials", "credentials.json", "secrets", "secrets.json",
			"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa":
			return false
		}
		if strings.HasPrefix(part, ".env.") || strings.HasPrefix(part, "git~") || strings.HasPrefix(part, ".git~") {
			return false
		}
		switch path.Ext(part) {
		case ".pem", ".key", ".p12", ".pfx", ".jks", ".kdbx":
			return false
		}
	}
	return true
}

// snapshotPathInfo rejects links and nondirectory ancestors. It returns nil
// for a missing path or a path under a missing directory, not for other errors.
func snapshotPathInfo(root *os.Root, name string) (fs.FileInfo, error) {
	local := ""
	for part := range strings.SplitSeq(name, "/") {
		local = filepath.Join(local, part)
		info, err := root.Lstat(local)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, ErrInvalidPath
		}
		if local == filepath.FromSlash(name) {
			return info, nil
		}
		if !info.IsDir() {
			return nil, ErrInvalidPath
		}
	}
	return nil, ErrInvalidPath
}

func readSnapshotFile(root *os.Root, name string, info fs.FileInfo, remaining int64) ([]byte, error) {
	if !info.Mode().IsRegular() {
		return nil, ErrInvalidPath
	}
	if info.Size() > remaining {
		return nil, ErrOutputLimit
	}
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !sameSnapshotFile(info, opened) {
		return nil, errors.New("source file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, remaining+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > remaining {
		return nil, ErrOutputLimit
	}
	after, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !sameSnapshotFile(opened, after) || int64(len(data)) != after.Size() {
		return nil, errors.New("source file changed while reading")
	}
	return data, nil
}

func sameSnapshotFile(a, b fs.FileInfo) bool {
	return b.Mode().IsRegular() && os.SameFile(a, b) && a.Mode() == b.Mode() &&
		a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (change snapshotChange) apply(root *os.Root) error {
	name := filepath.FromSlash(change.name)
	before, err := snapshotPathInfo(root, change.name)
	if err != nil {
		return err
	}
	if change.before == nil && before != nil || change.before != nil && (before == nil || !sameSnapshotFile(change.before, before)) {
		return errors.New("destination file changed after inspection")
	}
	if change.remove {
		return root.Remove(name)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	if before == nil {
		// Exclusive creation protects an unrelated file even if one appears
		// after inspection. The caller retains the worktree on write errors.
		return writeSnapshotFile(root, name, change.data, 0o600, false)
	}
	// Never truncate in place: the existing file may have other hard links.
	tmp := filepath.Join(filepath.Dir(name), ".zarlcode-snapshot-"+rand.Text())
	if err := writeSnapshotFile(root, tmp, change.data, before.Mode().Perm(), true); err != nil {
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		return errors.Join(err, root.Remove(tmp))
	}
	return nil
}

func writeSnapshotFile(root *os.Root, name string, data []byte, mode fs.FileMode, preserveMode bool) error {
	perm := mode
	if preserveMode {
		perm = 0o600
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil && preserveMode {
		err = f.Chmod(mode)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, root.Remove(name))
	}
	return nil
}
