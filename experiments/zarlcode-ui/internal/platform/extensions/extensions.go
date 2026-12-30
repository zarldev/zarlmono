// Package extensions discovers declarative desktop contributions in user configuration.
package extensions

import (
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	maxEntries       = 128
	maxManifests     = 32
	maxManifestBytes = 16 << 10
	maxPanelTools    = 32
)

var (
	// ErrInvalid identifies an unsafe extension entry, invalid manifest, or discovery limit violation.
	ErrInvalid = errors.New("invalid desktop extension configuration")

	slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
	toolPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
)

// Contributions holds literal prompt drafts and exact tool-name filters for
// review panels. Keys are extension names followed by a dot and an item slug.
// Callers own the returned maps and slices.
type Contributions struct {
	Prompts map[string]string
	Panels  map[string][]string
}

type manifest struct {
	Version int      `json:"version"`
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Prompts []prompt `json:"prompts"`
	Panels  []panel  `json:"panels"`
}

type prompt struct {
	Slug string `json:"slug"`
	Text string `json:"text"`
}

type panel struct {
	Slug  string   `json:"slug"`
	Tools []string `json:"tools"`
}

// Load reads version 1 JSON manifests directly inside the OS user config
// directory's zarlcode-desktop/extensions subdirectory. Only manifests with
// enabled set to true contribute; all discovered manifests are validated.
// Missing directories return empty maps. Any failure returns no contributions.
// Load never searches the workspace or writes to the filesystem.
func Load() (Contributions, error) {
	result := Contributions{Prompts: make(map[string]string), Panels: make(map[string][]string)}
	dir, err := openExtensionDir()
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return Contributions{}, err
	}
	defer dir.Close()

	names, err := dir.Readdirnames(maxEntries + 1)
	if err != nil && err != io.EOF {
		return Contributions{}, fmt.Errorf("list desktop extensions: %w", err)
	}
	if len(names) > maxEntries {
		return Contributions{}, fmt.Errorf("%w: extensions directory exceeds %d entries", ErrInvalid, maxEntries)
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !strings.HasSuffix(name, ".json") })
	if len(names) > maxManifests {
		return Contributions{}, fmt.Errorf("%w: extensions directory exceeds %d manifests", ErrInvalid, maxManifests)
	}
	slices.Sort(names)

	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		m, err := readManifest(dir, name)
		if err != nil {
			return Contributions{}, fmt.Errorf("extension manifest %q: %w", name, err)
		}
		if _, duplicate := seen[m.Name]; duplicate {
			return Contributions{}, fmt.Errorf("extension manifest %q: %w: duplicate extension name %q", name, ErrInvalid, m.Name)
		}
		seen[m.Name] = struct{}{}
		if !m.Enabled {
			continue
		}
		for _, item := range m.Prompts {
			result.Prompts[m.Name+"."+item.Slug] = item.Text
		}
		for _, item := range m.Panels {
			result.Panels[m.Name+"."+item.Slug] = item.Tools
		}
	}
	return result, nil
}

func openExtensionDir() (*os.File, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate user config directory: %w", err)
	}
	if !filepath.IsAbs(base) {
		return nil, fmt.Errorf("%w: user config directory must be absolute", ErrInvalid)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, fmt.Errorf("open user config root: %w", err)
	}
	defer root.Close()
	config, err := root.Open(".")
	if err != nil {
		return nil, fmt.Errorf("open user config directory: %w", err)
	}
	defer config.Close()

	// Root provides the trusted anchor. Its own child opens follow in-root
	// symlinks; use no-follow opens on single names from pinned directories.
	desktop, err := openChild(config, "zarlcode-desktop", os.ModeDir)
	if err != nil {
		return nil, fmt.Errorf("open desktop config directory: %w", err)
	}
	defer desktop.Close()
	dir, err := openChild(desktop, "extensions", os.ModeDir)
	if err != nil {
		return nil, fmt.Errorf("open extensions directory: %w", err)
	}
	return dir, nil
}

func readManifest(dir *os.File, name string) (manifest, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return manifest{}, fmt.Errorf("%w: expected a single local filename", ErrInvalid)
	}
	file, err := openChild(dir, name, 0)
	if err != nil {
		return manifest{}, fmt.Errorf("open: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxManifestBytes+1))
	if err != nil {
		return manifest{}, fmt.Errorf("read: %w", err)
	}
	if len(data) > maxManifestBytes {
		return manifest{}, fmt.Errorf("%w: manifest exceeds %d bytes", ErrInvalid, maxManifestBytes)
	}

	var m manifest
	if err := json.Unmarshal(data, &m, json.RejectUnknownMembers(true)); err != nil {
		return manifest{}, fmt.Errorf("%w: parse manifest: %w", ErrInvalid, err)
	}
	if err := m.validate(); err != nil {
		return manifest{}, err
	}
	return m, nil
}

func (m manifest) validate() error {
	if m.Version != 1 {
		return fmt.Errorf("%w: expected manifest version 1", ErrInvalid)
	}
	if !slugPattern.MatchString(m.Name) {
		return fmt.Errorf("%w: extension name must be a lowercase slug", ErrInvalid)
	}
	seen := make(map[string]struct{}, len(m.Prompts)+len(m.Panels))
	claim := func(kind, slug string) error {
		if !slugPattern.MatchString(slug) {
			return fmt.Errorf("%w: %s identifier must be a lowercase slug", ErrInvalid, kind)
		}
		if _, duplicate := seen[slug]; duplicate {
			return fmt.Errorf("%w: duplicate contribution slug %q", ErrInvalid, slug)
		}
		seen[slug] = struct{}{}
		return nil
	}
	for _, item := range m.Prompts {
		if err := claim("prompt", item.Slug); err != nil {
			return err
		}
		if strings.TrimSpace(item.Text) == "" {
			return fmt.Errorf("%w: prompt %q must contain nonblank text", ErrInvalid, item.Slug)
		}
	}
	for _, item := range m.Panels {
		if err := claim("panel", item.Slug); err != nil {
			return err
		}
		if len(item.Tools) == 0 || len(item.Tools) > maxPanelTools {
			return fmt.Errorf("%w: panel %q must list 1–%d tool names", ErrInvalid, item.Slug, maxPanelTools)
		}
		tools := make(map[string]struct{}, len(item.Tools))
		for _, tool := range item.Tools {
			if !toolPattern.MatchString(tool) {
				return fmt.Errorf("%w: panel %q must use exact tool names", ErrInvalid, item.Slug)
			}
			if _, duplicate := tools[tool]; duplicate {
				return fmt.Errorf("%w: panel %q contains a duplicate tool name", ErrInvalid, item.Slug)
			}
			tools[tool] = struct{}{}
		}
	}
	return nil
}
