// Package recovery stores opt-in desktop window state, not runner state.
package recovery

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// Limit bounds the number of sessions eagerly opened at startup.
const Limit = 32
const maxBytes = 2 << 20

// Tab references a saved session in the launch workspace. An empty ID is a
// draft-only tab. Never put command output, attachments or model keys here.
type Tab struct {
	ID    string `json:"session,omitempty"`
	Draft string `json:"draft,omitempty"`
	Name  string `json:"name,omitempty"`
}

// State holds only user-chosen widths, never viewport-constrained sizes.
type State struct {
	Tabs      []Tab `json:"tabs"`
	Active    int   `json:"active"`
	Sidebar   int   `json:"sidebar"`
	Inspector int   `json:"inspector"`
	Expanded  int   `json:"expanded"`
}

type snapshot struct {
	Version   int    `json:"version"`
	Workspace string `json:"workspace"`
	State
}

// Store owns one workspace's recovery file. Only one window can write or
// restore it at a time. Close releases the advisory lock even after errors.
type Store struct {
	workspace string
	dir       *os.Root
	lock      *os.File
}

// Exists checks for an opt-in without creating files during ordinary startup.
func Exists(config, workspace string) bool {
	_, err := os.Lstat(filepath.Join(location(config, workspace), "window.json"))
	return err == nil
}

func location(config, workspace string) string {
	return filepath.Join(config, "zarlcode-desktop", "recovery", fmt.Sprintf("%x", sha256.Sum256([]byte(workspace))))
}

// Open acquires a private, workspace-specific directory. The workspace is
// always supplied by the launcher; stored paths are never used to open files.
func Open(config, workspace string) (*Store, error) {
	if !filepath.IsAbs(config) || !filepath.IsAbs(workspace) {
		return nil, errors.New("recovery needs absolute config and workspace paths")
	}
	path := location(config, workspace)
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, fmt.Errorf("create recovery directory: %w", err)
	}
	for folder := path; folder != filepath.Clean(config); folder = filepath.Dir(folder) {
		info, err := os.Lstat(folder)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || folder == path && info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("recovery directory is not private")
		}
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil, fmt.Errorf("open recovery directory: %w", err)
	}
	lock, err := lockDirectory(dir)
	if err != nil {
		_ = dir.Close()
		return nil, err
	}
	return &Store{workspace: workspace, dir: dir, lock: lock}, nil
}

// Close releases this window's ownership without deleting its snapshot.
func (s *Store) Close() {
	_ = s.lock.Close()
	_ = s.dir.Close()
}

func (s State) validate() error {
	if len(s.Tabs) > Limit || s.Active < 0 || s.Active >= max(1, len(s.Tabs)) {
		return errors.New("invalid recovery tab count or selection")
	}
	for _, width := range []int{s.Sidebar, s.Inspector, s.Expanded} {
		if width < 0 || width > 32768 {
			return errors.New("invalid recovery pane size")
		}
	}
	seen := make(map[string]bool)
	for _, tab := range s.Tabs {
		if len(tab.ID) > 512 || len(tab.Name) > 1024 || !utf8.ValidString(tab.Draft) || seen[tab.ID] {
			return errors.New("invalid or duplicate recovery tab")
		}
		if tab.ID != "" {
			seen[tab.ID] = true
		}
	}
	return nil
}

// Read validates the complete file before permitting even one resume attempt.
func (s *Store) Read() (State, error) {
	info, err := s.dir.Lstat("window.json")
	if err != nil {
		return State{}, fmt.Errorf("locate recovery snapshot: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > maxBytes {
		return State{}, errors.New("unsafe or oversized recovery snapshot")
	}
	file, err := s.dir.Open("window.json")
	if err != nil {
		return State{}, fmt.Errorf("open recovery snapshot: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	var payload snapshot
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &payload) != nil || payload.Version != 1 || payload.Workspace != s.workspace {
		return State{}, errors.New("invalid or incompatible recovery snapshot")
	}
	if err := payload.validate(); err != nil {
		return State{}, err
	}
	return payload.State, nil
}

// Save syncs a private file before atomically replacing the previous snapshot.
func (s *Store) Save(state State) error {
	if err := state.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(snapshot{Version: 1, Workspace: s.workspace, State: state})
	if err != nil || len(data) > maxBytes {
		return errors.New("recovery snapshot exceeds 2 MiB")
	}
	// Only the lock holder can have staged this name. A crash may leave it.
	if err := s.dir.Remove("pending"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("clear interrupted recovery write: %w", err)
	}
	file, err := s.dir.OpenFile("pending", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("stage recovery snapshot: %w", err)
	}
	defer s.dir.Remove("pending")
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write recovery snapshot: %w", err)
	}
	if err := s.dir.Rename("pending", "window.json"); err != nil {
		return fmt.Errorf("replace recovery snapshot: %w", err)
	}
	return nil
}

// Forget removes only desktop recovery data, never the session database.
func (s *Store) Forget() error {
	for _, name := range []string{"pending", "window.json"} {
		if err := s.dir.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove recovery snapshot: %w", err)
		}
	}
	return nil
}
