// Package platform owns the desktop composition root. Views consume its
// capability and runtime projections; they do not create registries themselves.
package platform

import (
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/config"
)

type Platform struct {
	Catalog  *capability.Catalog
	Commands *command.Registry
	Config   config.Profile
}

func New() (*Platform, error) {
	catalog, err := capability.NewCatalog()
	if err != nil {
		return nil, err
	}
	return &Platform{
		Catalog:  catalog,
		Commands: command.NewRegistry(),
		Config: config.Profile{
			Scope:       config.ScopeGlobal,
			Enabled:     make(map[string]bool),
			Labels:      make(map[string]string),
			Order:       make(map[string]int),
			Keybindings: make(map[string]string),
		},
	}, nil
}
