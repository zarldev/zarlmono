// Package workspace provides read-only views of a local Git worktree.
package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	diffLimit       = 64 << 10
	statusLimit     = 8 << 20
	filterKeysLimit = 64 << 10
	truncatedDiff   = "\n[diff truncated]\n"
)

var (
	// ErrNotRepository means the supplied directory is not a Git worktree root.
	ErrNotRepository = errors.New("not a Git worktree root")
	// ErrInvalidPath means a diff path is not a literal, worktree-relative Git path.
	ErrInvalidPath = errors.New("invalid worktree path")
	// ErrOutputLimit means Git produced more status or configuration data than can be inspected.
	ErrOutputLimit = errors.New("Git output exceeds inspection limit")
)

// Status is a worktree snapshot. Branch is "(detached)" for detached HEAD and
// is the intended branch name for an unborn HEAD. Ahead and Behind are relative
// to the locally available upstream, or both zero when none is available.
type Status struct {
	Branch        string
	Ahead, Behind int
	Files         []File
}

// File is a worktree-relative change. A detected rename uses the destination
// path; keep the value returned by Inspect to preview the full rename in Diff.
// A staged deletion and an untracked recreation can have separate entries.
type File struct {
	Path                        string
	Staged, Unstaged, Untracked bool
	renameFrom                  string
	renameStaged                bool
}

// Inspect reports changes at a Git worktree root, including untracked names but
// not their contents. It does not inspect submodules. Git uses repository-local
// metadata, but not user, system, or inherited environment configuration.
// A missing executable wraps exec.ErrNotFound; cancellation wraps the context error.
func Inspect(ctx context.Context, root string) (Status, error) {
	repo, err := openRepository(ctx, root)
	if err != nil {
		return Status{}, fmt.Errorf("inspect Git status: %w", err)
	}
	out, exceeded, err := repo.run(ctx, statusLimit, "status", "--porcelain=v2", "-z", "--branch",
		"--ahead-behind", "--untracked-files=all", "--find-renames=50%", "--ignore-submodules=all")
	if err != nil {
		return Status{}, fmt.Errorf("inspect Git status: %w", err)
	}
	if exceeded {
		return Status{}, fmt.Errorf("inspect Git status: %w", ErrOutputLimit)
	}
	return parseStatus(ctx, string(out))
}

// Diff previews the selected side of a tracked change: HEAD to index if staged,
// and index to worktree otherwise. Untracked entries return an empty preview
// without invoking Git. Output is at most 64 KiB, including a truncation marker
// if necessary. Submodule changes and external content drivers are not shown.
func Diff(ctx context.Context, root string, file File, staged bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("preview Git diff: %w", err)
	}
	if file.Untracked {
		return "", nil
	}
	if !validPath(file.Path) {
		return "", ErrInvalidPath
	}
	repo, err := openRepository(ctx, root)
	if err != nil {
		return "", fmt.Errorf("preview Git diff: %w", err)
	}
	args := []string{"diff", "--patch", "--no-color", "--no-ext-diff", "--no-textconv", "--no-relative",
		"--ignore-submodules=all", "--find-renames=50%"}
	if staged {
		args = append(args, "--cached")
	}
	args = append(args, "--", file.Path)
	if file.renameFrom != "" && file.renameStaged == staged {
		if !validPath(file.renameFrom) {
			return "", ErrInvalidPath
		}
		args = append(args, file.renameFrom)
	}
	out, exceeded, err := repo.run(ctx, diffLimit, args...)
	if err != nil {
		return "", fmt.Errorf("preview Git diff: %w", err)
	}
	if !exceeded {
		return string(out), nil
	}
	end := diffLimit - len(truncatedDiff)
	for end > 0 && !utf8.RuneStart(out[end]) {
		end--
	}
	return string(out[:end]) + truncatedDiff, nil
}

func validPath(name string) bool {
	local := filepath.FromSlash(name)
	return name != "." && path.Clean(name) == name && filepath.IsLocal(local) &&
		filepath.ToSlash(filepath.Clean(local)) == name && !strings.ContainsRune(name, 0)
}

type repository struct {
	root    string
	options []string
}

func openRepository(ctx context.Context, root string) (repository, error) {
	if err := ctx.Err(); err != nil {
		return repository{}, err
	}
	if root == "" {
		return repository{}, ErrNotRepository
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return repository{}, fmt.Errorf("resolve worktree root: %w", err)
	}
	gitDir := filepath.Join(root, ".git")
	if _, err := os.Lstat(gitDir); errors.Is(err, fs.ErrNotExist) {
		return repository{}, ErrNotRepository
	} else if err != nil {
		return repository{}, fmt.Errorf("locate worktree metadata: %w", err)
	}
	// Explicit paths support Git files (linked worktrees) without discovering
	// an enclosing repository or honoring a configured worktree override.
	repo := repository{root: root, options: []string{
		"--git-dir=" + gitDir, "--work-tree=" + root, "--no-pager", "--no-optional-locks", "--literal-pathspecs",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.attributesFile=" + os.DevNull, "-c", "core.quotePath=false",
		"-c", "core.untrackedCache=false", "-c", "status.renames=true",
	}}
	// Git still needs repository config for format and upstream metadata.
	// Status and worktree diff can both invoke clean/process filters; override
	// configured drivers in memory before either command sees tracked content.
	out, exceeded, err := repo.run(ctx, filterKeysLimit, "config", "--includes", "--null", "--name-only",
		"--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`)
	var exit *exec.ExitError
	switch {
	case err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1):
		return repository{}, fmt.Errorf("read Git filter settings: %w", err)
	case exceeded:
		return repository{}, fmt.Errorf("read Git filter settings: %w", ErrOutputLimit)
	}
	for key := range strings.SplitSeq(string(out), "\x00") {
		if key == "" {
			continue
		}
		valueEnv := "ZARLCODE_GIT_FILTER_EMPTY"
		if strings.HasSuffix(key, ".required") {
			valueEnv = "ZARLCODE_GIT_FILTER_FALSE"
		}
		// --config-env splits on the final '='; driver names can contain '='.
		repo.options = append(repo.options, "--config-env="+key+"="+valueEnv)
	}
	return repo, nil
}

func (r repository) run(ctx context.Context, limit int, args ...string) ([]byte, bool, error) {
	commandCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(commandCtx, "git", append(r.options[:len(r.options):len(r.options)], args...)...)
	cmd.Dir = r.root
	// Do not pass inherited Git overrides, configuration, tracing, or helpers.
	// The empty protocol allowlist also blocks fetching on Git versions that
	// predate GIT_NO_LAZY_FETCH (e.g. when a partial clone is missing a blob).
	cmd.Env = []string{
		"LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0",
		"ZARLCODE_GIT_FILTER_EMPTY=", "ZARLCODE_GIT_FILTER_FALSE=false",
	}
	cmd.WaitDelay = time.Second
	out := boundedOutput{remaining: limit, stop: stop}
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if out.exceeded {
		return out.buf.Bytes(), true, nil
	}
	return out.buf.Bytes(), false, err
}

type boundedOutput struct {
	buf       bytes.Buffer
	remaining int
	exceeded  bool
	stop      context.CancelFunc
}

func (out *boundedOutput) Write(p []byte) (int, error) {
	keep := min(len(p), out.remaining)
	out.buf.Write(p[:keep])
	out.remaining -= keep
	if keep < len(p) && !out.exceeded {
		out.exceeded = true
		out.stop()
	}
	return len(p), nil
}

func parseStatus(ctx context.Context, records string) (Status, error) {
	var status Status
	var rename File
	for records != "" {
		if err := ctx.Err(); err != nil {
			return Status{}, fmt.Errorf("parse Git status: %w", err)
		}
		var entry string
		var ok bool
		entry, records, ok = strings.Cut(records, "\x00")
		if !ok || entry == "" {
			return Status{}, errors.New("incomplete Git status record")
		}
		if rename.Path != "" {
			rename.renameFrom = entry
			status.Files = append(status.Files, rename)
			rename = File{}
			continue
		}
		switch entry[0] {
		case '#':
			switch {
			case strings.HasPrefix(entry, "# branch.head "):
				status.Branch = strings.TrimPrefix(entry, "# branch.head ")
			case strings.HasPrefix(entry, "# branch.ab "):
				var err error
				status.Ahead, status.Behind, err = parseDivergence(strings.TrimPrefix(entry, "# branch.ab "))
				if err != nil {
					return Status{}, err
				}
			}
		case '1', '2', 'u':
			file, err := parseTracked(entry)
			if err != nil {
				return Status{}, err
			}
			if entry[0] == '2' {
				rename = file
			} else {
				status.Files = append(status.Files, file)
			}
		case '?':
			if len(entry) < 3 || entry[1] != ' ' {
				return Status{}, errors.New("invalid Git untracked status record")
			}
			status.Files = append(status.Files, File{Path: entry[2:], Untracked: true})
		default:
			return Status{}, errors.New("unknown Git status record")
		}
	}
	if rename.Path != "" || status.Branch == "" {
		return Status{}, errors.New("incomplete Git status output")
	}
	return status, nil
}

func parseTracked(entry string) (File, error) {
	// Porcelain v2 has a fixed number of metadata fields per record type.
	// Do not split the remainder: paths can contain spaces, tabs and newlines.
	fields := 9
	switch entry[0] {
	case '2':
		fields = 10
	case 'u':
		fields = 11
	}
	parts := strings.SplitN(entry, " ", fields)
	if len(parts) != fields || len(parts[1]) != 2 || parts[fields-1] == "" {
		return File{}, errors.New("invalid Git tracked status record")
	}
	x, y := parts[1][0], parts[1][1]
	return File{Path: parts[fields-1], Staged: x != '.', Unstaged: y != '.', renameStaged: x == 'R' || x == 'C'}, nil
}

func parseDivergence(counts string) (ahead, behind int, err error) {
	left, right, ok := strings.Cut(counts, " ")
	if !ok || !strings.HasPrefix(left, "+") || !strings.HasPrefix(right, "-") {
		return 0, 0, errors.New("invalid Git branch divergence")
	}
	ahead, err = strconv.Atoi(left[1:])
	if err != nil || ahead < 0 {
		return 0, 0, errors.New("invalid Git ahead count")
	}
	behind, err = strconv.Atoi(right[1:])
	if err != nil || behind < 0 {
		return 0, 0, errors.New("invalid Git behind count")
	}
	return ahead, behind, nil
}
