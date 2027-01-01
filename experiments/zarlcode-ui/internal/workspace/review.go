package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Review is a local snapshot, not permission to mutate. Diff shows the net
// tracked working state relative to the original base, bounded to 64 KiB.
// Head is the exact managed commit to pass back after explicit confirmation.
// Summary reports untracked paths by count only; their contents are not read.
type Review struct {
	Diff, Head, Summary     string
	CanIntegrate, CanRemove bool
}

// Compare previews a managed checkout and explains why integration or removal
// might be unavailable. It does not modify either checkout or its Git index.
func Compare(ctx context.Context, m Managed) (Review, error) {
	state, err := inspectReview(ctx, m)
	if err != nil {
		return Review{}, fmt.Errorf("compare session worktree: %w", err)
	}
	out, exceeded, err := state.managed.run(ctx, diffLimit, "diff", "--patch", "--no-color", "--no-ext-diff", "--no-textconv", "--no-relative", "--ignore-submodules=all", m.Base, "--")
	if err != nil {
		return Review{}, fmt.Errorf("compare session worktree diff: %w", err)
	}
	patch := string(out)
	if exceeded {
		end := diffLimit - len(truncatedDiff)
		for end > 0 && !utf8.RuneStart(out[end]) {
			end--
		}
		patch = string(out[:end]) + truncatedDiff
	}
	return Review{
		Diff: patch, Head: state.tree.Head,
		Summary:     state.summary(),
		CanIntegrate: state.integrationBlock == "", CanRemove: state.removalBlock == "",
	}, nil
}

// Integrate fast-forwards the original source branch to the exact reviewed
// commit. It rechecks eligibility and never creates a commit or overwrites
// ignored files. Concurrent external Git/filesystem operations must be avoided.
func Integrate(ctx context.Context, m Managed, expectedHead string) error {
	state, err := reviewForAction(ctx, m, expectedHead)
	if err != nil {
		return fmt.Errorf("integrate session worktree: %w", err)
	}
	if state.integrationBlock != "" {
		return fmt.Errorf("integrate session worktree: %s", state.integrationBlock)
	}
	// Explicit flags and an empty branch mergeOptions prevent local settings
	// from opting into a merge commit, autostash, or ignoring safeguards.
	_, err = reviewGit(ctx, state.source,
		"--config-env=branch."+m.BaseBranch+".mergeOptions=ZARLCODE_GIT_FILTER_EMPTY",
		"-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "rerere.enabled=false",
		"-c", "submodule.recurse=false", "merge", "--ff-only", "--no-autostash",
		"--no-overwrite-ignore", "--no-verify-signatures", "--no-gpg-sign", "--no-edit",
		"--no-stat", "--no-log", "--no-progress", "--", expectedHead)
	if err != nil {
		return fmt.Errorf("fast-forward source worktree: %w", err)
	}
	return nil
}

// Remove removes only the clean, merged managed checkout, retaining its branch.
// It rechecks eligibility, including ignored files and Git's worktree lock,
// and never forces removal. Concurrent external Git/filesystem operations must
// be avoided during removal.
func Remove(ctx context.Context, m Managed, expectedHead string) error {
	state, err := reviewForAction(ctx, m, expectedHead)
	if err != nil {
		return fmt.Errorf("remove session worktree: %w", err)
	}
	if state.removalBlock != "" {
		return fmt.Errorf("remove session worktree: %s", state.removalBlock)
	}
	if _, err := reviewGit(ctx, state.source, "worktree", "remove", "--", m.Root); err != nil {
		return fmt.Errorf("remove Git worktree: %w", err)
	}
	return nil
}

type reviewState struct {
	managed, source                 repository
	tree, destination               Worktree
	working, destinationWorking     reviewWorkingState
	integrationBlock, removalBlock string
}

func (s reviewState) summary() string {
	parts := []string{s.working.summary("Managed"), s.destinationWorking.summary("Source")}
	if s.integrationBlock == "" {
		parts = append(parts, "Integration: fast-forward available.")
	} else {
		parts = append(parts, "Integration unavailable: "+s.integrationBlock+".")
	}
	if s.removalBlock == "" {
		parts = append(parts, "Removal: managed commit is already merged; the branch will be kept.")
	} else {
		parts = append(parts, "Removal unavailable: "+s.removalBlock+".")
	}
	return strings.Join(parts, "\n")
}

func reviewForAction(ctx context.Context, m Managed, expectedHead string) (reviewState, error) {
	if !reviewOID(expectedHead) {
		return reviewState{}, errors.New("expected head must be a full Git commit ID")
	}
	state, err := inspectReview(ctx, m)
	if err != nil {
		return reviewState{}, err
	}
	if state.tree.Head != expectedHead {
		return reviewState{}, errors.New("managed HEAD changed since review")
	}
	// Status and filesystem inspection can take time. Check the registration,
	// HEADs and protection flags again before handing the mutation to Git.
	tree, destination, err := reviewWorktrees(ctx, state.source, m)
	if err != nil {
		return reviewState{}, err
	}
	if tree != state.tree || destination != state.destination {
		return reviewState{}, errors.New("worktree registration or HEAD changed during validation")
	}
	return state, nil
}

func inspectReview(ctx context.Context, m Managed) (reviewState, error) {
	if err := ctx.Err(); err != nil {
		return reviewState{}, err
	}
	dir, err := managedDirectory(m.Source)
	if err != nil {
		return reviewState{}, fmt.Errorf("locate session worktree storage: %w", err)
	}
	// Create pairs this private storage location with the corresponding random
	// branch; a checkout elsewhere (even on a session/* branch) is not ours.
	id := filepath.Base(m.Root)
	if m.Root != filepath.Join(dir, id) || !reviewSessionID(id) || m.Branch != "session/"+id ||
		!reviewOID(m.Base) || m.Root == m.Source {
		return reviewState{}, errors.New("invalid managed worktree identity")
	}
	managed, managedDir, common, err := openReviewRepository(ctx, m.Root, true)
	if err != nil {
		return reviewState{}, fmt.Errorf("validate managed repository: %w", err)
	}
	source, sourceDir, sourceCommon, err := openReviewRepository(ctx, m.Source, false)
	if err != nil {
		return reviewState{}, fmt.Errorf("validate source repository: %w", err)
	}
	if common != sourceCommon || managedDir == sourceDir {
		return reviewState{}, errors.New("managed and source worktrees are not distinct checkouts of the same repository")
	}
	if m.BaseBranch != "" {
		if _, err := reviewGit(ctx, source, "check-ref-format", "refs/heads/"+m.BaseBranch); err != nil {
			return reviewState{}, fmt.Errorf("validate original source branch: %w", err)
		}
	}
	base, err := reviewGit(ctx, source, "rev-parse", "--verify", "--end-of-options", m.Base+"^{commit}")
	if err != nil {
		return reviewState{}, fmt.Errorf("resolve original base commit: %w", err)
	}
	if base != m.Base+"\n" {
		return reviewState{}, errors.New("base is not an exact Git commit ID")
	}
	tree, destination, err := reviewWorktrees(ctx, source, m)
	if err != nil {
		return reviewState{}, err
	}
	working, err := inspectReviewWorking(ctx, managed, managedDir)
	if err != nil {
		return reviewState{}, fmt.Errorf("inspect managed working state: %w", err)
	}
	destinationWorking, err := inspectReviewWorking(ctx, source, sourceDir)
	if err != nil {
		return reviewState{}, fmt.Errorf("inspect source working state: %w", err)
	}
	state := reviewState{managed: managed, source: source, tree: tree, destination: destination,
		working: working, destinationWorking: destinationWorking}
	if err := state.evaluate(ctx, m); err != nil {
		return reviewState{}, err
	}
	return state, nil
}

func reviewSessionID(id string) bool {
	// crypto/rand.Text currently uses 26 unpadded base32 characters and may
	// increase that length in future Go versions.
	if len(id) < 26 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

func reviewOID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return strings.Trim(id, "0") != ""
}

func openReviewRepository(ctx context.Context, root string, linkedOnly bool) (repository, string, string, error) {
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return repository{}, "", "", err
	}
	if !filepath.IsAbs(root) || physical != root {
		return repository{}, "", "", errors.New("worktree root must be an absolute physical path")
	}
	gitfile := filepath.Join(root, ".git")
	marker, err := os.Lstat(gitfile)
	if err != nil {
		return repository{}, "", "", err
	}
	if !marker.Mode().IsRegular() && (linkedOnly || !marker.IsDir()) {
		return repository{}, "", "", errors.New("unexpected worktree .git marker")
	}
	repo, err := openRepository(ctx, root)
	if err != nil {
		return repository{}, "", "", err
	}
	repo.options = append(repo.options, "--no-replace-objects")
	gitDir, err := reviewGitPath(ctx, repo, "--git-dir")
	if err != nil {
		return repository{}, "", "", err
	}
	common, err := reviewGitPath(ctx, repo, "--git-common-dir")
	if err != nil {
		return repository{}, "", "", err
	}
	if linkedOnly || gitDir != common {
		if filepath.Dir(gitDir) != filepath.Join(common, "worktrees") {
			return repository{}, "", "", errors.New("unexpected linked worktree Git directory")
		}
		// The gitfile points to the Git administration directory; its gitdir
		// file must point back to this gitfile, not just any registered checkout.
		backlink, err := readReviewBacklink(gitDir)
		if err != nil {
			return repository{}, "", "", err
		}
		if backlink != gitfile {
			return repository{}, "", "", errors.New("Git worktree backlink does not match its root")
		}
	}
	if _, err := os.Lstat(filepath.Join(common, "info", "grafts")); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return repository{}, "", "", err
		}
		return repository{}, "", "", errors.New("Git grafts obscure the original commit history")
	}
	return repo, gitDir, common, nil
}

func reviewGitPath(ctx context.Context, repo repository, arg string) (string, error) {
	out, err := reviewGit(ctx, repo, "rev-parse", "--path-format=absolute", arg)
	if err != nil {
		return "", err
	}
	path := strings.TrimSuffix(out, "\n")
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) || physical != path {
		return "", errors.New("Git directory must be an absolute physical path")
	}
	return path, nil
}

func reviewWorktrees(ctx context.Context, source repository, m Managed) (Worktree, Worktree, error) {
	worktrees, err := source.listWorktrees(ctx)
	if err != nil {
		return Worktree{}, Worktree{}, fmt.Errorf("list registered worktrees: %w", err)
	}
	var tree, destination Worktree
	for _, candidate := range worktrees {
		switch candidate.Root {
		case m.Root:
			tree = candidate
		case m.Source:
			destination = candidate
		}
	}
	if !reviewOID(tree.Head) || !reviewOID(destination.Head) {
		return Worktree{}, Worktree{}, errors.New("both worktrees must be registered with valid HEAD commits")
	}
	return tree, destination, nil
}

func (s *reviewState) evaluate(ctx context.Context, m Managed) error {
	block := ""
	switch {
	case s.tree.Locked || s.tree.Prunable:
		block = "managed worktree is locked or prunable"
	case s.tree.Branch != m.Branch:
		block = "managed worktree is no longer on its session branch"
	case m.BaseBranch == "" || s.destination.Branch != m.BaseBranch:
		block = "source is not on the original local branch"
	case s.destination.Locked || s.destination.Prunable:
		block = "source worktree is locked or prunable"
	case s.working.inProgress || s.destinationWorking.inProgress:
		block = "another Git operation is in progress"
	case s.working.protected || s.destinationWorking.protected:
		block = "submodules or index protection flags prevent a safe operation"
	case s.working.dirty():
		block = "managed worktree has uncommitted changes"
	}
	if block != "" {
		s.integrationBlock, s.removalBlock = block, block
		return nil
	}

	descends, err := reviewAncestor(ctx, s.source, m.Base, s.tree.Head)
	if err != nil {
		return err
	}
	switch {
	case s.destination.Head != m.Base:
		s.integrationBlock = "source HEAD moved from the original base; automatic conflict resolution is not supported"
	case !descends:
		s.integrationBlock = "managed HEAD does not descend from the original base"
	case s.tree.Head == m.Base:
		s.integrationBlock = "no committed updates to integrate"
	case s.destinationWorking.dirty():
		s.integrationBlock = "source worktree has uncommitted changes"
	}

	if s.working.ignored != 0 {
		s.removalBlock = "managed worktree contains ignored paths"
		return nil
	}
	merged, err := reviewAncestor(ctx, s.source, s.tree.Head, s.destination.Head)
	if err != nil {
		return err
	}
	if !merged {
		s.removalBlock = "managed HEAD is not merged into the source branch"
		return nil
	}
	extra, err := hasExtraReviewFiles(ctx, s.managed.root, s.working.tracked)
	if err != nil {
		return fmt.Errorf("inspect managed tree for extra files: %w", err)
	}
	if extra {
		s.removalBlock = "managed worktree contains untracked or special filesystem entries"
	}
	return nil
}

func reviewAncestor(ctx context.Context, repo repository, ancestor, descendant string) (bool, error) {
	_, err := reviewGit(ctx, repo, "merge-base", "--is-ancestor", ancestor, descendant)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check commit ancestry: %w", err)
	}
	return true, nil
}

func reviewGit(ctx context.Context, repo repository, args ...string) (string, error) {
	out, exceeded, err := repo.run(ctx, statusLimit, args...)
	if exceeded {
		return "", ErrOutputLimit
	}
	return string(out), err
}
