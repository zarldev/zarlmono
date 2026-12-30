// Package command defines the centralized keyboard/action registry.
// It describes actions and shortcuts; UI code owns execution and focus routing.
package command

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ID is a stable command name used by profiles and action dispatch.
type ID string

// Descriptor describes an action and its default or effective shortcut.
type Descriptor struct {
	ID            ID
	Title         string
	Description   string
	Shortcut      string
	Slash         string // optional exact composer alias, including its leading slash
	Contexts      []string
	FixedShortcut bool
}

var (
	// ErrUnknownCommand indicates an override used an unregistered command ID.
	ErrUnknownCommand = errors.New("unknown command")
	// ErrInvalidShortcut indicates an override used an unsupported key chord.
	ErrInvalidShortcut = errors.New("invalid shortcut")
	// ErrFixedShortcut indicates an override targeted a shortcut owned elsewhere.
	ErrFixedShortcut = errors.New("fixed shortcut")
	// ErrShortcutConflict indicates two commands or a reserved key share a chord.
	ErrShortcutConflict = errors.New("shortcut conflict")
)

// Valid checks that a descriptor has a usable ID and title.
func (d Descriptor) Valid() error {
	if strings.TrimSpace(string(d.ID)) == "" {
		return fmt.Errorf("command ID is required")
	}
	if strings.TrimSpace(d.Title) == "" {
		return fmt.Errorf("command %q title is required", d.ID)
	}
	return nil
}

// Registry owns the descriptors shared by action discovery and keyboard routing.
type Registry struct {
	items map[ID]Descriptor
}

// NewRegistry creates an empty command registry.
func NewRegistry() *Registry { return &Registry{items: make(map[ID]Descriptor)} }

// Configure installs defaults and applies profile overrides as one transaction.
// Defaults replace descriptors with the same IDs; other registrations are retained.
// An empty override unbinds its action. Reserved chords are unavailable to overrides.
func (r *Registry) Configure(defaults []Descriptor, overrides map[string]string, reserved ...string) error {
	staged := Registry{items: maps.Clone(r.items)}
	for _, item := range defaults {
		delete(staged.items, item.ID)
		if err := staged.Register(item); err != nil {
			return err
		}
	}
	for _, key := range slices.Sorted(maps.Keys(overrides)) {
		id := ID(key)
		item, ok := staged.items[id]
		if !ok {
			return fmt.Errorf("%w %q", ErrUnknownCommand, id)
		}
		if item.FixedShortcut {
			return fmt.Errorf("command %q: %w", id, ErrFixedShortcut)
		}
		shortcut, err := parseShortcut(overrides[key])
		if err != nil {
			return fmt.Errorf("command %q: %w", id, err)
		}
		if shortcut != "" {
			for _, chord := range reserved {
				if normalize(shortcut) == normalize(chord) {
					return fmt.Errorf("command %q: %w: %s is reserved", id, ErrShortcutConflict, shortcut)
				}
			}
		}
		item.Shortcut = shortcut
		staged.items[id] = item
	}
	items := staged.Snapshot()
	for i, item := range items {
		shortcut := normalize(item.Shortcut)
		if shortcut == "" {
			continue
		}
		for _, other := range items[:i] {
			if shortcut == normalize(other.Shortcut) && contextsOverlap(item.Contexts, other.Contexts) {
				return fmt.Errorf("%w: %s is used by %q and %q", ErrShortcutConflict, item.Shortcut, other.ID, item.ID)
			}
		}
	}
	r.items = staged.items
	return nil
}

// Register adds one command without changing other registrations.
func (r *Registry) Register(item Descriptor) error {
	if err := item.Valid(); err != nil {
		return err
	}
	if _, exists := r.items[item.ID]; exists {
		return fmt.Errorf("command %q is already registered", item.ID)
	}
	item.Contexts = slices.Clone(item.Contexts)
	r.items[item.ID] = item
	return nil
}

// Snapshot returns independent descriptors ordered by command ID.
func (r *Registry) Snapshot() []Descriptor {
	items := make([]Descriptor, 0, len(r.items))
	for _, id := range slices.Sorted(maps.Keys(r.items)) {
		item := r.items[id]
		item.Contexts = slices.Clone(item.Contexts)
		items = append(items, item)
	}
	return items
}

// Resolve looks up an unambiguous binding in the given context.
func (r *Registry) Resolve(shortcut, context string) (Descriptor, bool) {
	shortcut = normalize(shortcut)
	if shortcut == "" {
		return Descriptor{}, false
	}
	context = strings.TrimSpace(context)
	var match Descriptor
	for _, item := range r.items {
		if normalize(item.Shortcut) != shortcut || !hasContext(item.Contexts, context) {
			continue
		}
		if match.ID != "" {
			return Descriptor{}, false
		}
		match = item
	}
	match.Contexts = slices.Clone(match.Contexts)
	return match, match.ID != ""
}

func normalize(value string) string {
	parts := strings.Split(strings.ToLower(value), "+")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
		switch parts[i] {
		case "control", "meta", "cmd", "command":
			parts[i] = "ctrl"
		}
	}
	switch parts[len(parts)-1] {
	case "minus":
		parts[len(parts)-1] = "-"
	case "equal":
		parts[len(parts)-1] = "="
	}
	// Modifier order does not affect the chord. The last part is the key.
	slices.Sort(parts[:len(parts)-1])
	return strings.Join(parts, "+")
}

// Overrides support Ctrl/Meta, optional Shift, and a letter, digit, comma/period/
// slash, minus, equal, Enter, or F1–F12. Function keys also work without modifiers.
func parseShortcut(raw string) (string, error) {
	chord := normalize(raw)
	if chord == "" {
		return "", nil
	}
	parts := strings.Split(chord, "+")
	key := parts[len(parts)-1]
	functionKey := slices.Contains([]string{"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12"}, key)
	switch {
	case len(parts) == 1 && functionKey:
		return strings.ToUpper(key), nil
	case (len(parts) == 2 && parts[0] == "ctrl") || (len(parts) == 3 && parts[0] == "ctrl" && parts[1] == "shift"):
		if functionKey || key == "enter" || len(key) == 1 && strings.Contains("abcdefghijklmnopqrstuvwxyz0123456789,./-=", key) {
			display := strings.ToUpper(key)
			if key == "enter" {
				display = "Enter"
			}
			if len(parts) == 3 {
				return "Ctrl+Shift+" + display, nil
			}
			return "Ctrl+" + display, nil
		}
	}
	return "", fmt.Errorf("%w %q", ErrInvalidShortcut, raw)
}

func contextsOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 || slices.Contains(a, "global") || slices.Contains(b, "global") {
		return true
	}
	for _, context := range a {
		if slices.Contains(b, context) {
			return true
		}
	}
	return false
}

func hasContext(contexts []string, context string) bool {
	if len(contexts) == 0 || context == "" {
		return true
	}
	for _, candidate := range contexts {
		if candidate == context || candidate == "global" {
			return true
		}
	}
	return false
}
