package preferences

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
	"github.com/zarldev/zarlmono/zkit/db"
)

// Provider is an offline settings view of a registered provider. Name and
// Models are route IDs; Status describes configuration, not authentication.
type Provider struct {
	Name         string
	Status       string
	DefaultModel string
	Models       []string
}

// Providers lists built-in and persisted providers without probing endpoints,
// unlocking credentials, or changing persisted state. A configured credential
// may still be locked or expired; its contents are never read.
func Providers(ctx context.Context, store *db.Store, root string) ([]Provider, error) {
	svc := prefs.NewService(store, nil, root)
	endpoint, err := svc.LiteLLMBaseURL(ctx)
	invalidGateway := errors.Is(err, prefs.ErrInvalidLiteLLMGateway)
	if err != nil && !invalidGateway {
		return nil, fmt.Errorf("read LiteLLM gateway: %w", err)
	}
	defs := backends.BuiltinDefinitions()
	for i := range defs {
		if defs[i].AdapterType != backends.AdapterTypes.LITELLM {
			continue
		}
		if invalidGateway {
			defs[i].Enabled = false
			defs[i].BaseURL = ""
		} else if endpoint != "" {
			defs[i].BaseURL = endpoint
		}
	}
	registry := backends.NewRegistry(backends.WithProviderDefinitions(defs), backends.WithStore(store))
	if err := registry.Reload(ctx); err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	keys, err := store.ListAPIKeyProviders(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("list configured credentials: %w", err)
	}
	configured := make(map[string]bool, len(keys))
	for _, name := range keys {
		configured[name] = true
	}
	// The registry can include a stored override alongside a built-in. Its
	// last definition wins for routing, so present each stable ID just once.
	byName := make(map[string]Provider)
	for _, def := range registry.All() {
		status := "not set"
		switch {
		case !def.Enabled:
			status = "disabled"
		case configured[def.Name]:
			status = "configured"
		case def.AdapterType == backends.AdapterTypes.GOOGLEVERTEX:
			status = "external credentials"
		case def.Builtin && (def.Name == backends.DefaultBuiltinName.String() || def.Name == backends.NameOllama.String()):
			status = "local"
		}
		models := make([]string, 0, len(def.SeedModels)+1)
		seen := make(map[string]bool, len(def.SeedModels)+1)
		for _, id := range append([]string{def.DefaultModel}, def.SeedModels...) {
			if id != "" && !seen[id] {
				models = append(models, id)
				seen[id] = true
			}
		}
		byName[def.Name] = Provider{Name: def.Name, Status: status, DefaultModel: def.DefaultModel, Models: models}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]Provider, 0, len(names))
	for _, name := range names {
		out = append(out, byName[name])
	}
	return out, nil
}
