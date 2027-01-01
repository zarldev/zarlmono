package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const maxCommandFileBytes = 16 << 10

// LoadUserKeybindings reads the optional zarlcode-desktop/keybindings.json in
// os.UserConfigDir. The file is a JSON object mapping command IDs to shortcut
// strings. It is never resolved relative to an active workspace.
func LoadUserKeybindings() (map[string]string, error) {
	return loadUserStrings("keybindings.json")
}

var templateName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)

// LoadUserPrompts reads declarative draft text. Names are scoped to the
// prompt namespace; templates do not accept executable actions or expansion.
func LoadUserPrompts() (map[string]string, error) {
	prompts, err := loadUserStrings("prompts.json")
	if err != nil {
		return nil, err
	}
	for name, text := range prompts {
		if !templateName.MatchString(name) || strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("invalid template in prompts.json: expected a lowercase slug and nonempty text")
		}
	}
	return prompts, nil
}

// LoadUserPanels reads named tool filters. The only contribution allowed is
// a list of exact tool names, never a command line, URL or code reference.
func LoadUserPanels() (map[string][]string, error) {
	definitions, err := loadUserStrings("panels.json")
	if err != nil {
		return nil, err
	}
	panels := make(map[string][]string, len(definitions))
	for name, filter := range definitions {
		names := strings.Fields(filter)
		if !templateName.MatchString(name) || len(names) == 0 || len(names) > 32 {
			return nil, fmt.Errorf("invalid panels.json entry: expected a slug and 1–32 tool names")
		}
		for _, tool := range names {
			if len(tool) > 128 || strings.IndexFunc(tool, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r))
			}) >= 0 {
				return nil, fmt.Errorf("panel %q: invalid tool name", name)
			}
		}
		panels[name] = names
	}
	return panels, nil
}

func loadUserStrings(filename string) (map[string]string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate user command file: %w", err)
	}
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("user config directory must be absolute")
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open user config directory: %w", err)
	}
	defer root.Close()
	const subdir = "zarlcode-desktop"
	info, err := root.Lstat(subdir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect desktop config directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("desktop config must be a directory, not a link or file")
	}
	path := filepath.Join(subdir, filename)
	fileInfo, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect user command file: %w", err)
	}
	if !fileInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("user command file must be a regular file")
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open user command file: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxCommandFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read user command file: %w", err)
	}
	if len(data) > maxCommandFileBytes {
		return nil, fmt.Errorf("user command file exceeds %d bytes", maxCommandFileBytes)
	}
	kind := "shortcut"
	if filename == "prompts.json" {
		kind = "prompt"
	}
	bindings, err := decodeStrings(data, kind)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", filename, err)
	}
	return bindings, nil
}

func decodeStrings(data []byte, kind string) (map[string]string, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil {
		return nil, err
	} else if token != json.Delim('{') {
		return nil, fmt.Errorf("expected a string mapping")
	}
	bindings := make(map[string]string)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		id := token.(string) // JSON object keys are always strings.
		if _, exists := bindings[id]; exists {
			return nil, fmt.Errorf("duplicate command %q", id)
		}
		var value *string
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("command %q: %w", id, err)
		}
		if value == nil {
			return nil, fmt.Errorf("command %q: expected a %s string", id, kind)
		}
		bindings[id] = *value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after the object")
	}
	return bindings, nil
}
