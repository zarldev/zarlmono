package config

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

const (
	profileFilename    = "profile.json"
	maxProfileBytes    = 64 << 10
	maxWorkspaceScopes = 64
	maxOverrideEntries = 256
	maxWorkspaceBytes  = 4096
	maxIDBytes         = 256
	maxLabelBytes      = 256
	maxKeybindingBytes = 64
	maxOrder           = 1_000_000
)

// ErrInvalidProfile indicates an unsafe file location or invalid profile data.
var ErrInvalidProfile = errors.New("invalid desktop profile")

type profileDocument struct {
	Global     jsontext.Value `json:"global"`
	Workspaces jsontext.Value `json:"workspaces"`
}

type profileOverrides struct {
	Labels      jsontext.Value `json:"labels"`
	Order       jsontext.Value `json:"order"`
	Keybindings jsontext.Value `json:"keybindings"`
}

// LoadUserProfile reads the optional zarlcode-desktop/profile.json under
// os.UserConfigDir. The global overrides are followed by overrides for the
// exact cleaned absolute workspaceRoot, if present. Workspace paths are keys,
// not locations to read, and are never expanded or resolved through symlinks.
func LoadUserProfile(workspaceRoot string) (Profile, error) {
	data, err := readUserProfile()
	if err != nil {
		return Profile{}, fmt.Errorf("read %s: %w", profileFilename, err)
	}
	if data == nil {
		return Profile{}, nil
	}
	profile, err := decodeProfile(data, workspaceRoot)
	if err != nil {
		return Profile{}, fmt.Errorf("parse %s: %w: %w", profileFilename, ErrInvalidProfile, err)
	}
	return profile, nil
}

func readUserProfile() ([]byte, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate user config directory: %w", err)
	}
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("%w: user config directory must be absolute", ErrInvalidProfile)
	}
	root, err := openProfileRoot(filepath.Clean(dir), os.Lstat, os.OpenRoot)
	if err != nil || root == nil {
		return nil, err
	}
	defer root.Close()
	desktop, err := openProfileRoot("zarlcode-desktop", root.Lstat, root.OpenRoot)
	if err != nil || desktop == nil {
		return nil, err
	}
	defer desktop.Close()

	before, err := desktop.Lstat(profileFilename)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect config file: %w", err)
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: expected a regular config file, not a symlink or special file", ErrInvalidProfile)
	}
	file, err := desktop.Open(profileFilename)
	if err != nil {
		return nil, fmt.Errorf("open config file: %w", err)
	}
	defer file.Close()
	if err := checkProfileEntry(profileFilename, before, desktop.Lstat, file.Stat); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxProfileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProfileBytes {
		return nil, fmt.Errorf("%w: file exceeds %d bytes", ErrInvalidProfile, maxProfileBytes)
	}
	return data, nil
}

func openProfileRoot(name string, lstat func(string) (os.FileInfo, error), open func(string) (*os.Root, error)) (*os.Root, error) {
	before, err := lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect config directory: %w", err)
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("%w: expected a config directory, not a symlink or file", ErrInvalidProfile)
	}
	root, err := open(name)
	if err != nil {
		return nil, fmt.Errorf("open config directory: %w", err)
	}
	if err := checkProfileEntry(name, before, lstat, func() (os.FileInfo, error) { return root.Stat(".") }); err != nil {
		_ = root.Close()
		return nil, err
	}
	return root, nil
}

// Check both the opened handle and its directory entry before reading through it.
func checkProfileEntry(name string, before os.FileInfo, lstat func(string) (os.FileInfo, error), stat func() (os.FileInfo, error)) error {
	opened, err := stat()
	if err != nil {
		return fmt.Errorf("inspect open config entry: %w", err)
	}
	current, err := lstat(name)
	if err != nil {
		return fmt.Errorf("recheck config entry: %w", err)
	}
	if current.Mode()&os.ModeSymlink != 0 || !os.SameFile(before, opened) || !os.SameFile(before, current) {
		return fmt.Errorf("%w: config entry changed while opening", ErrInvalidProfile)
	}
	return nil
}

func decodeProfile(data jsontext.Value, workspaceRoot string) (Profile, error) {
	var doc profileDocument
	if err := decodeProfileObject(data, &doc); err != nil {
		return Profile{}, err
	}
	global, err := decodeProfileOverrides(doc.Global)
	if err != nil {
		return Profile{}, fmt.Errorf("global: %w", err)
	}
	if len(doc.Global) != 0 {
		global.Scope = ScopeGlobal
	}
	workspaces, err := decodeProfileMap(doc.Workspaces, maxWorkspaceScopes)
	if err != nil {
		return Profile{}, fmt.Errorf("workspaces: %w", err)
	}
	var workspace Profile
	for _, root := range slices.Sorted(maps.Keys(workspaces)) {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root || !profileText(root, maxWorkspaceBytes) {
			return Profile{}, fmt.Errorf("workspace root must be a clean absolute path: %q", root)
		}
		entry, err := decodeProfileOverrides(workspaces[root])
		if err != nil {
			return Profile{}, fmt.Errorf("workspace %q: %w", root, err)
		}
		if filepath.IsAbs(workspaceRoot) && root == filepath.Clean(workspaceRoot) {
			entry.Scope = ScopeWorkspace
			workspace = entry
		}
	}
	return Merge(global, workspace), nil
}

func decodeProfileOverrides(data jsontext.Value) (Profile, error) {
	if len(data) == 0 {
		return Profile{}, nil
	}
	var overrides profileOverrides
	if err := decodeProfileObject(data, &overrides); err != nil {
		return Profile{}, err
	}
	labels, err := decodeProfileEntries(overrides.Labels, jsontext.KindString, func(label string) bool {
		return strings.TrimSpace(label) != "" && profileText(label, maxLabelBytes)
	})
	if err != nil {
		return Profile{}, fmt.Errorf("labels: %w", err)
	}
	order, err := decodeProfileEntries(overrides.Order, jsontext.KindNumber, func(order int) bool {
		return -maxOrder <= order && order <= maxOrder
	})
	if err != nil {
		return Profile{}, fmt.Errorf("order: %w", err)
	}
	keys, err := decodeProfileEntries(overrides.Keybindings, jsontext.KindString, func(chord string) bool {
		// The command registry validates effective chord syntax and conflicts.
		return profileText(chord, maxKeybindingBytes)
	})
	if err != nil {
		return Profile{}, fmt.Errorf("keybindings: %w", err)
	}
	return Profile{Labels: labels, Order: order, Keybindings: keys}, nil
}

func decodeProfileObject(data jsontext.Value, dst any) error {
	if data.Kind() != jsontext.KindBeginObject {
		return fmt.Errorf("expected an object")
	}
	return json.Unmarshal(data, dst, json.RejectUnknownMembers(true))
}

func decodeProfileMap(data jsontext.Value, limit int) (map[string]jsontext.Value, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var values map[string]jsontext.Value
	if err := decodeProfileObject(data, &values); err != nil {
		return nil, err
	}
	if len(values) > limit {
		return nil, fmt.Errorf("expected at most %d entries", limit)
	}
	return values, nil
}

func decodeProfileEntries[T string | int](data jsontext.Value, kind jsontext.Kind, valid func(T) bool) (map[string]T, error) {
	entries, err := decodeProfileMap(data, maxOverrideEntries)
	if err != nil || entries == nil {
		return nil, err
	}
	values := make(map[string]T, len(entries))
	for _, id := range slices.Sorted(maps.Keys(entries)) {
		if id == "" || strings.TrimSpace(id) != id || strings.ContainsAny(id, `/\`) || !profileText(id, maxIDBytes) {
			return nil, fmt.Errorf("invalid override ID %q", id)
		}
		raw := entries[id]
		if raw.Kind() != kind {
			return nil, fmt.Errorf("%q: expected a JSON %s", id, kind)
		}
		var value T
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, fmt.Errorf("%q: %w", id, err)
		}
		if !valid(value) {
			return nil, fmt.Errorf("%q: value is empty, out of bounds, or contains non-printing characters", id)
		}
		values[id] = value
	}
	return values, nil
}

func profileText(value string, maxBytes int) bool {
	return len(value) <= maxBytes && strings.IndexFunc(value, func(r rune) bool { return !unicode.IsPrint(r) }) == -1
}
