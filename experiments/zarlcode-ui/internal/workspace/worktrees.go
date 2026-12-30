package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// ChildWorktrees lists immediate directory names with a local .git file or
// directory. It never runs Git, follows a directory link, or reads a gitfile.
// A candidate isn't inspected as a repository until the user chooses it.
func ChildWorktrees(ctx context.Context, root string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if root == "" {
		return nil, ErrNotRepository
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, fmt.Errorf("open workspace: %w", err)
	}
	defer dir.Close()
	var names []string
	for {
		entries, err := dir.ReadDir(128)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("list project folders: %w", err)
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !entry.IsDir() || entry.Name() == ".git" {
				continue
			}
			marker, err := os.Lstat(filepath.Join(root, entry.Name(), ".git"))
			if err != nil || !(marker.Mode().IsRegular() || marker.IsDir()) {
				continue
			}
			if len(names) == 1024 {
				return nil, ErrOutputLimit
			}
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names, nil
}
