package code

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/zarldev/zarlmono/zkit/filesystem"
)

// resolvePlanPath creates and validates the two plan directories one component
// at a time. Plan artifacts deliberately reject symlinked directory or file
// components, even when the link remains inside the workspace: the carve-out is
// a trusted planning sink, not a general alias for workspace writes.
func resolvePlanPath(ws Workspace, name string) (string, error) {
	root := ws.Root()
	for _, dir := range []string{filepath.Join(root, ".zarlcode"), filepath.Join(root, PlansDir)} {
		info, err := os.Lstat(dir)
		switch {
		case os.IsNotExist(err):
			if err := os.Mkdir(dir, filesystem.ModePublicDir); err != nil { // #nosec G301 -- shared workspace plans, not private session state.
				return "", fmt.Errorf("create plan directory %q: %w", dir, err)
			}
		case err != nil:
			return "", err
		case info.Mode()&os.ModeSymlink != 0:
			return "", fmt.Errorf("plan directory %q must not be a symlink", dir)
		case !info.IsDir():
			return "", fmt.Errorf("plan directory %q is not a directory", dir)
		}
	}
	abs := filepath.Join(root, PlansDir, name+".md")
	info, err := os.Lstat(abs)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("plan file %q must not be a symlink", name)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("plan file %q is not a regular file", name)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return abs, nil
}
