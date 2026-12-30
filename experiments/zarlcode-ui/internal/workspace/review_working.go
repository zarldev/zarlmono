package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type reviewWorkingState struct {
	changed, untracked, ignored int
	inProgress, protected       bool
	tracked                     map[string]string // Git index path to mode
}

func (s reviewWorkingState) dirty() bool {
	return s.changed != 0 || s.untracked != 0
}

func (s reviewWorkingState) summary(label string) string {
	return fmt.Sprintf("%s working state: %d tracked changes, %d untracked paths, %d ignored paths.",
		label, s.changed, s.untracked, s.ignored)
}

func inspectReviewWorking(ctx context.Context, repo repository, gitDir string) (reviewWorkingState, error) {
	state := reviewWorkingState{tracked: make(map[string]string)}
	for _, name := range [...]string{
		"MERGE_HEAD", "MERGE_MSG", "MERGE_AUTOSTASH", "AUTO_MERGE", "SQUASH_MSG",
		"CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD", "rebase-apply", "rebase-merge",
		"sequencer", "BISECT_START", "BISECT_LOG", "index.lock", "HEAD.lock",
	} {
		_, err := os.Lstat(filepath.Join(gitDir, name))
		switch {
		case err == nil:
			state.inProgress = true
		case !errors.Is(err, fs.ErrNotExist):
			return reviewWorkingState{}, fmt.Errorf("inspect Git operation marker: %w", err)
		}
	}

	// Use NUL delimiters throughout and don't invoke submodule status. Index
	// protection and gitlinks are checked independently of porcelain status.
	index, err := reviewGit(ctx, repo, "ls-files", "--stage", "-v", "-z", "--")
	if err != nil {
		return reviewWorkingState{}, fmt.Errorf("inspect Git index: %w", err)
	}
	if err := state.inspectIndex(ctx, index); err != nil {
		return reviewWorkingState{}, err
	}
	out, err := reviewGit(ctx, repo, "-c", "core.filemode=true", "-c", "core.checkStat=default",
		"-c", "core.trustctime=true", "status", "--porcelain=v2", "-z", "--branch", "--no-ahead-behind",
		"--no-renames", "--untracked-files=all", "--ignore-submodules=all", "--")
	if err != nil {
		return reviewWorkingState{}, fmt.Errorf("inspect Git status: %w", err)
	}
	status, err := parseStatus(ctx, out)
	if err != nil {
		return reviewWorkingState{}, err
	}
	for _, file := range status.Files {
		if file.Untracked {
			state.untracked++
		} else {
			state.changed++
		}
	}

	// Even a staged-only gitlink deletion must not be hidden by the worktree
	// status policy. No submodule working directory is consulted for this diff.
	if !state.protected && state.changed == 0 {
		staged, err := reviewGit(ctx, repo, "diff", "--cached", "--name-only", "-z", "--no-renames",
			"--ignore-submodules=none", "--no-ext-diff", "--no-textconv", "HEAD", "--")
		if err != nil {
			return reviewWorkingState{}, fmt.Errorf("inspect staged changes: %w", err)
		}
		state.changed, err = countReviewPaths(ctx, staged)
		if err != nil {
			return reviewWorkingState{}, err
		}
	}

	ignored, err := reviewGit(ctx, repo, "ls-files", "--others", "--ignored", "--exclude-standard", "-z", "--")
	if err != nil {
		return reviewWorkingState{}, fmt.Errorf("inspect ignored Git paths: %w", err)
	}
	state.ignored, err = countReviewPaths(ctx, ignored)
	if err != nil {
		return reviewWorkingState{}, err
	}
	return state, nil
}

func (s *reviewWorkingState) inspectIndex(ctx context.Context, records string) error {
	for records != "" {
		if err := ctx.Err(); err != nil {
			return err
		}
		var entry string
		var terminated bool
		entry, records, terminated = strings.Cut(records, "\x00")
		header, name, separated := strings.Cut(entry, "\t")
		fields := strings.Split(header, " ")
		if !terminated || !separated || len(fields) != 4 || len(fields[0]) != 1 ||
			!reviewOID(fields[2]) || len(fields[3]) != 1 || fields[3][0] < '0' || fields[3][0] > '3' || !validPath(name) {
			return errors.New("invalid Git index record")
		}
		mode := fields[1]
		switch mode {
		case "100644", "100755", "120000":
		case "160000":
			s.protected = true
		default:
			return errors.New("unexpected Git index mode")
		}
		// Only a normal cached stage-zero entry is eligible. Lowercase tags
		// from -v are assume-unchanged; S is skip-worktree.
		if fields[0] != "H" || fields[3] != "0" {
			s.protected = true
		}
		s.tracked[name] = mode
	}
	return nil
}

func countReviewPaths(ctx context.Context, records string) (int, error) {
	count := 0
	for records != "" {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		var name string
		var terminated bool
		name, records, terminated = strings.Cut(records, "\x00")
		if !terminated || !validPath(strings.TrimSuffix(name, "/")) {
			return 0, errors.New("invalid Git path record")
		}
		count++
	}
	return count, nil
}

func readReviewBacklink(gitDir string) (string, error) {
	const backlinkLimit = 32 << 10
	path := filepath.Join(gitDir, "gitdir")
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("locate Git worktree backlink: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("Git worktree backlink is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open Git worktree backlink: %w", err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("stat Git worktree backlink: %w", err)
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return "", errors.New("Git worktree backlink changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, backlinkLimit+1))
	if err != nil {
		return "", fmt.Errorf("read Git worktree backlink: %w", err)
	}
	if len(data) > backlinkLimit {
		return "", ErrOutputLimit
	}
	backlink, complete := strings.CutSuffix(string(data), "\n")
	if !complete || !filepath.IsAbs(backlink) || filepath.Clean(backlink) != backlink || strings.ContainsRune(backlink, 0) {
		return "", errors.New("Git worktree backlink must be a complete absolute path")
	}
	return backlink, nil
}

// Git can omit entries such as empty directories and special files from
// status, yet worktree remove deletes the entire checkout. Verify that all
// entries are tracked leaves or their parents, without traversing symlinks.
func hasExtraReviewFiles(ctx context.Context, root string, tracked map[string]string) (bool, error) {
	parents := make(map[string]struct{})
	for name := range tracked {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if _, exists := parents[parent]; exists {
				break
			}
			parents[parent] = struct{}{}
		}
	}
	var seen int
	var extra bool
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if path == root && entry.IsDir() {
			return nil
		}
		name := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		if name == ".git" && entry.Type().IsRegular() {
			return nil
		}
		if entry.IsDir() {
			if _, ok := parents[name]; ok {
				return nil
			}
		} else {
			mode := tracked[name]
			if (mode == "100644" || mode == "100755") && entry.Type().IsRegular() ||
				mode == "120000" && entry.Type() == fs.ModeSymlink {
				seen++
				return nil
			}
		}
		extra = true
		return fs.SkipAll
	})
	if err != nil {
		return false, err
	}
	return extra || seen != len(tracked), nil
}
