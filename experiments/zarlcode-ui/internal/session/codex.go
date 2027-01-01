package session

import (
	"context"
	"fmt"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/preferences"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/oauth/codex"
)

// Luna is the initial desktop model until a shared target is selected.
const Luna = "gpt-6-luna"

func desktopTarget(ctx context.Context, s *engine.Settings) (engine.ProviderSpec, error) {
	return preferences.Target(ctx, s, engine.ProviderSpec{Name: codex.CredProvider, Model: Luna})
}

// NextModel reads the next desktop route without connecting to the provider.
func NextModel(ctx context.Context, store *db.Store, root string) (string, error) {
	spec, err := desktopTarget(ctx, engine.NewSettings(store, nil, nil, root))
	if err != nil {
		return "", err
	}
	return spec.Name + " / " + spec.Model, nil
}

// ModelLabel reports the current runner target, or the pending route before startup.
func (t *Thread) ModelLabel(pending string) string {
	if t.live == nil {
		return pending
	}
	target := t.live.RunTarget()
	return target.Spec.Name + " / " + target.Model
}

// PrepareDesktop resolves the new session's model using zarlcode's own credentials.
func PrepareDesktop(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
	s, err := engine.OpenSettings(ctx, root, nil)
	if err != nil {
		return nil, engine.TargetUpdate{}, fmt.Errorf("%w: %w", errSettings, err)
	}
	spec, err := desktopTarget(ctx, s)
	if err != nil {
		_ = s.Close()
		return nil, engine.TargetUpdate{}, fmt.Errorf("%w: %w", errSettings, err)
	}
	target, err := s.PrepareTargetCached(ctx, spec)
	if err != nil {
		_ = s.Close()
		return nil, engine.TargetUpdate{}, fmt.Errorf("prepare %s: %w", spec.Name, err)
	}
	return s, target, nil
}
