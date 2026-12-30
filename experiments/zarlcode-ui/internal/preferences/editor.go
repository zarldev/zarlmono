package preferences

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/db"
)

// FollowTarget opts the desktop into the shared zarlcode provider/model pair.
// Existing CLI preferences must not silently change an existing desktop route.
const FollowTarget = "desktop_follow_target"

// Target resolves a new session's route without constructing a client or
// requesting credentials. The engine owns inheritance and backend policy.
func Target(ctx context.Context, s *engine.Settings, fallback engine.ProviderSpec) (engine.ProviderSpec, error) {
	choice, err := s.Svc.GetSetting(ctx, prefs.ScopeEffective, FollowTarget)
	if err != nil && !errors.Is(err, prefs.ErrNotFound) {
		return engine.ProviderSpec{}, fmt.Errorf("read desktop route: %w", err)
	}
	if choice.Value == "on" {
		return s.ActiveProvider(ctx, engine.ProviderSpec{Name: prefs.DefaultProvider, Model: prefs.DefaultModel}), nil
	}
	fallback.CodexEffort = s.CodexEffort(ctx, fallback)
	return fallback, nil
}

// Editor stages one scope at a time. Only Apply touches persistent settings.
type Editor struct {
	Fields    []Field
	Providers []Provider
	Servers   []string
	Scope     prefs.Scope
	service   *prefs.Service
	values    map[prefs.Scope]map[string]string
	pending   map[string]prefs.SettingChange
}

// Open takes a scoped snapshot of known, non-credential settings. The store
// belongs to the window; opening this view does not activate any service.
func Open(ctx context.Context, store *db.Store, root string) (Editor, error) {
	e := Editor{service: prefs.NewService(store, nil, root), Scope: prefs.ScopeWorkspace, values: make(map[prefs.Scope]map[string]string), pending: make(map[string]prefs.SettingChange)}
	e.Fields = append([]Field{{Key: FollowTarget, Section: "models & routing", Label: "follow zarlcode settings", Help: "Use the provider and model below for new sessions. Off keeps the desktop on Codex / gpt-6-luna.", Default: "off", Choices: []string{"off", "on"}}}, Catalog()...)
	for _, scope := range []prefs.Scope{prefs.ScopeGlobal, prefs.ScopeWorkspace} {
		values := make(map[string]string)
		for _, f := range e.Fields {
			sv, err := e.service.GetSetting(ctx, scope, f.Key)
			if errors.Is(err, prefs.ErrNotFound) {
				continue
			}
			if err != nil {
				return Editor{}, fmt.Errorf("read %s: %w", f.Label, err)
			}
			value := sv.Value
			if sensitiveURL(value) {
				value = "[protected address]"
			}
			values[f.Key] = value
		}
		e.values[scope] = values
	}
	mode, err := e.service.CredentialProtection(ctx)
	if err != nil {
		return Editor{}, fmt.Errorf("read credential protection: %w", err)
	}
	e.values[prefs.ScopeGlobal][prefs.KeyCredentialProtection] = mode
	providers, err := Providers(ctx, store, root)
	if err != nil {
		return Editor{}, fmt.Errorf("list providers: %w", err)
	}
	e.Providers = providers
	servers, err := store.ListMCPServers(ctx)
	if err != nil {
		return Editor{}, fmt.Errorf("list mcp servers: %w", err)
	}
	for _, server := range servers {
		state := "disabled"
		if server.Enabled {
			state = "enabled"
		}
		e.Servers = append(e.Servers, server.Name+"  ·  "+server.Transport+"  ·  "+state)
	}
	return e, nil
}

func sensitiveURL(value string) bool {
	if !strings.Contains(value, "://") {
		return false
	}
	u, err := url.Parse(value)
	return err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != ""
}

// Dirty reports how many preferences have unapplied changes.
func (e Editor) Dirty() int { return len(e.pending) }

// Pending reports whether the current scope has a staged edit or reset for key.
func (e Editor) Pending(key string) bool {
	_, ok := e.pending[key]
	return ok
}

// ProtectionChanged updates the snapshot only after a successful migration.
func (e *Editor) ProtectionChanged(mode string) {
	e.values[prefs.ScopeGlobal][prefs.KeyCredentialProtection] = mode
}

// Discard restores all values to the last committed snapshot.
func (e *Editor) Discard() { clear(e.pending) }

// Value returns the displayed value and its origin for this scope.
func (e Editor) Value(field Field) (string, string) {
	if field.Key == prefs.KeyCredentialProtection {
		return e.values[prefs.ScopeGlobal][field.Key], "global"
	}
	change, staged := e.pending[field.Key]
	if staged && !change.Delete {
		return change.Value, "edited"
	}
	if !staged {
		if v, ok := e.values[e.Scope][field.Key]; ok {
			return v, e.Scope.String()
		}
	}
	if e.Scope == prefs.ScopeWorkspace {
		if v, ok := e.values[prefs.ScopeGlobal][field.Key]; ok {
			if field.Key == prefs.KeyModel && e.differentProvider() {
				return e.providerDefault(), "provider default"
			}
			return v, "global"
		}
	}
	if field.Key == prefs.KeyModel {
		return e.providerDefault(), "default"
	}
	return field.Default, "default"
}

func (e Editor) differentProvider() bool {
	global := e.values[prefs.ScopeGlobal][prefs.KeyProvider]
	if global == "" {
		global = prefs.DefaultProvider
	}
	provider, _ := e.Value(e.Lookup(prefs.KeyProvider))
	return global != provider
}

func (e Editor) providerDefault() string {
	provider, _ := e.Value(e.Lookup(prefs.KeyProvider))
	if provider == prefs.DefaultProvider {
		return prefs.DefaultModel
	}
	for _, p := range e.Providers {
		if p.Name == provider {
			return p.DefaultModel
		}
	}
	return ""
}

// Lookup resolves a row by its persisted key.
func (e Editor) Lookup(key string) Field {
	for _, f := range e.Fields {
		if f.Key == key {
			return f
		}
	}
	return Field{}
}

// ProviderKey links a model field to the corresponding route.
func ProviderKey(key string) string {
	if key == prefs.KeyModel {
		return prefs.KeyProvider
	}
	if strings.HasSuffix(key, "_model") {
		return strings.TrimSuffix(key, "model") + "provider"
	}
	return ""
}

// IsRoute distinguishes inference providers from web search backends.
func IsRoute(key string) bool {
	return key == prefs.KeyProvider || strings.HasSuffix(key, "_provider") && key != prefs.KeySearchProvider
}

func (e *Editor) stage(key, value string, remove bool) {
	prev, exists := e.values[e.Scope][key]
	if remove && !exists || !remove && exists && prev == value {
		delete(e.pending, key)
		return
	}
	e.pending[key] = prefs.SettingChange{Key: key, Value: value, Delete: remove}
}

// Set stages a value. A provider change also replaces its model so a model ID
// cannot accidentally be sent to a newly chosen backend.
func (e *Editor) Set(key, value string) {
	e.stage(key, value, false)
	if IsRoute(key) {
		modelKey := strings.TrimSuffix(key, "provider") + "model"
		model := ""
		if value == prefs.ActiveModelTarget {
			model = value
		}
		for _, p := range e.Providers {
			if p.Name == value {
				model = p.DefaultModel
				if key == prefs.KeyProvider && value == prefs.DefaultProvider {
					model = prefs.DefaultModel
				}
				break
			}
		}
		e.stage(modelKey, model, model == "")
	}
	if key == prefs.KeyProvider || key == prefs.KeyModel {
		e.stage(FollowTarget, "on", false)
	}
}

// Reset removes an override, including the paired model for a provider.
func (e *Editor) Reset(key string) {
	e.stage(key, "", true)
	if IsRoute(key) {
		e.stage(strings.TrimSuffix(key, "provider")+"model", "", true)
	}
}

// Apply validates the entire edit set before committing one transaction.
func (e *Editor) Apply(ctx context.Context) error {
	if len(e.pending) == 0 {
		return nil
	}
	changes := make([]prefs.SettingChange, 0, len(e.pending))
	for _, field := range e.Fields {
		ch, ok := e.pending[field.Key]
		if !ok {
			continue
		}
		if field.Key == prefs.KeyCredentialProtection {
			return errors.New("credential protection requires a separate migration")
		}
		if !ch.Delete {
			ch.Value = strings.TrimSpace(ch.Value)
			if ch.Value == "" {
				return fmt.Errorf("%s: enter a value or reset", field.Label)
			}
			if sensitiveURL(ch.Value) {
				return fmt.Errorf("%s: use a URL without credentials or query parameters", field.Label)
			}
			switch {
			case field.Key == FollowTarget:
				if !slices.Contains(field.Choices, ch.Value) {
					return errors.New("choose whether to follow the shared target")
				}
			case IsRoute(field.Key):
				if ch.Value == "claude-code" && e.Scope == prefs.ScopeGlobal {
					return errors.New("select claude-code in workspace settings only")
				}
				if !(field.Key != prefs.KeyProvider && ch.Value == prefs.ActiveModelTarget) && !slices.ContainsFunc(e.Providers, func(p Provider) bool { return p.Name == ch.Value && p.Status != "disabled" }) {
					return fmt.Errorf("%s: choose a registered provider", field.Label)
				}
			default:
				if err := Validate(field.Key, ch.Value); err != nil {
					return fmt.Errorf("%s: %w", field.Label, err)
				}
			}
		}
		changes = append(changes, ch)
	}
	if len(changes) != len(e.pending) {
		return errors.New("unknown setting")
	}
	if err := e.service.ApplySettings(ctx, e.Scope, changes...); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	for _, ch := range changes {
		if ch.Delete {
			delete(e.values[e.Scope], ch.Key)
		} else {
			e.values[e.Scope][ch.Key] = ch.Value
		}
	}
	e.Discard()
	return nil
}
