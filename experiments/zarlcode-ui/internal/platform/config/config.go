// Package config contains persisted user intent, separate from capability discovery
// and live runtime state.
package config

import (
	"cmp"
	"sort"
)

type Scope string

const (
	ScopeGlobal    Scope = "global"
	ScopeWorkspace Scope = "workspace"
	ScopeTask      Scope = "task"
)

type Profile struct {
	Scope       Scope
	Name        string
	Enabled     map[string]bool
	Labels      map[string]string
	Order       map[string]int
	Keybindings map[string]string
	Theme       string
}

// Merge applies profiles from broadest to narrowest scope. A later profile wins
// for scalar values and map entries, making precedence explicit and testable.
func Merge(profiles ...Profile) Profile {
	merged := Profile{
		Enabled:     make(map[string]bool),
		Labels:      make(map[string]string),
		Order:       make(map[string]int),
		Keybindings: make(map[string]string),
	}
	for _, profile := range profiles {
		if profile.Scope != "" {
			merged.Scope = profile.Scope
		}
		if profile.Name != "" {
			merged.Name = profile.Name
		}
		if profile.Theme != "" {
			merged.Theme = profile.Theme
		}
		for id, enabled := range profile.Enabled {
			merged.Enabled[id] = enabled
		}
		for id, label := range profile.Labels {
			merged.Labels[id] = label
		}
		for id, order := range profile.Order {
			merged.Order[id] = order
		}
		for command, binding := range profile.Keybindings {
			merged.Keybindings[command] = binding
		}
	}
	return merged
}

// CompareOrder puts explicitly ranked IDs first, in ascending rank order.
// IDs with equal ranks or without ranks compare equal so callers can keep their
// normal relative ordering.
func (p Profile) CompareOrder(a, b string) int {
	x, aRanked := p.Order[a]
	y, bRanked := p.Order[b]
	if aRanked != bRanked {
		if aRanked {
			return -1
		}
		return 1
	}
	return cmp.Compare(x, y)
}

func (p Profile) EnabledIDs() []string {
	ids := make([]string, 0, len(p.Enabled))
	for id, enabled := range p.Enabled {
		if enabled {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
