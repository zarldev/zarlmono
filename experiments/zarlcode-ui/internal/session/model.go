package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/preferences"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

// ErrModelNotReady means the conversation has not opened its live runner yet.
var ErrModelNotReady = errors.New("conversation has no live model")

// ModelChoices lists offline provider models for this conversation. The current
// and effective settings models are included even when absent from seed lists.
// Listing does not construct adapters, probe endpoints, or read credentials.
func (t *Thread) ModelChoices(ctx context.Context) (current prefs.ModelSelection, choices []prefs.ModelSelection, err error) {
	if t.live == nil {
		if t.Busy() {
			return current, nil, engine.ErrRuntimeBusy
		}
		return current, nil, ErrModelNotReady
	}
	if t.Busy() {
		return current, nil, engine.ErrRuntimeBusy
	}
	target := t.live.RunTarget()
	current = prefs.ModelSelection{Provider: target.Spec.Name, Model: target.Model}
	s := t.host.settings
	if s.Store == nil {
		return current, []prefs.ModelSelection{current}, nil
	}
	providers, err := preferences.Providers(ctx, s.Store, s.WorkspaceRoot())
	if err != nil {
		return current, nil, fmt.Errorf("list model choices: %w", err)
	}
	effective := s.ActiveProvider(ctx, engine.ProviderSpec{Name: prefs.DefaultProvider, Model: prefs.DefaultModel})
	seen := map[prefs.ModelSelection]bool{current: true}
	choices = append(choices, current)
	add := func(provider, model string) {
		choice := prefs.ModelSelection{Provider: provider, Model: model}
		if !seen[choice] {
			choices = append(choices, choice)
			seen[choice] = true
		}
	}
	for _, provider := range providers {
		if provider.Status == "disabled" {
			continue
		}
		if provider.Name == effective.Name {
			add(provider.Name, effective.Model)
		}
		if len(provider.Models) == 0 {
			add(provider.Name, "") // The backend supplies its default.
		}
		for _, model := range provider.Models {
			add(provider.Name, model)
		}
	}
	return current, choices, nil
}

// ModelSwitch is a staged target for one conversation. It owns its preparation
// worker; the view must finish or close it before closing the originating thread.
// The view owns all methods; the worker only publishes the prepared result.
type ModelSwitch struct {
	host     *runtime
	original engine.ProviderSpec
	cancel   context.CancelFunc
	done     chan struct{}
	target   engine.TargetUpdate
	err      error
	finished bool
}

// BeginModelSwitch prepares a target without blocking on provider construction.
// It never changes the active target or any workspace or global preferences.
func (t *Thread) BeginModelSwitch(ctx context.Context, selection prefs.ModelSelection) (*ModelSwitch, error) {
	if t.Busy() {
		return nil, engine.ErrRuntimeBusy
	}
	if t.live == nil {
		return nil, ErrModelNotReady
	}
	// Fail fast for queued or background work. Recheck admission at commit
	// rather than holding a reservation throughout provider construction.
	reservation, err := t.live.ReserveRuntime()
	if err != nil {
		return nil, err
	}
	original := t.live.RunTarget().Spec
	reservation.Release()

	s := t.host.settings
	spec := engine.ProviderSpec{Name: selection.Provider, Model: selection.Model}
	if selection.Provider == original.Name {
		// Preserve route-specific overrides only on their original provider.
		spec = original
		spec.Model = selection.Model
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	m := &ModelSwitch{host: t.host, original: original, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(m.done)
		defer cancel()
		spec.CodexEffort = s.CodexEffort(ctx, spec)
		m.target, m.err = s.PrepareTargetCached(ctx, spec)
		if m.err == nil {
			m.err = ctx.Err()
		}
	}()
	return m, nil
}

// Cancel prevents activation and signals preparation to stop. FinishModelSwitch
// or Close must still join the worker before releasing its dependencies.
func (m *ModelSwitch) Cancel() {
	m.finished = true
	m.cancel()
}

// Close cancels and joins an unfinished model switch without applying it.
func (m *ModelSwitch) Close() {
	m.Cancel()
	<-m.done
}

// FinishModelSwitch polls preparation. Once done, it can apply the target only
// to its original, still-idle conversation, using the harness's history checks.
// A rejected switch leaves the current target and retained history untouched.
func (t *Thread) FinishModelSwitch(m *ModelSwitch) (done bool, err error) {
	select {
	case <-m.done:
	default:
		return false, nil
	}
	if m.finished {
		return true, context.Canceled
	}
	m.finished = true
	if m.err != nil {
		return true, fmt.Errorf("prepare model: %w", m.err)
	}
	if t.Busy() || t.host != m.host {
		return true, engine.ErrRuntimeBusy
	}
	reservation, err := t.live.ReserveRuntime()
	if err != nil {
		return true, err
	}
	defer reservation.Release()
	if t.live.RunTarget().Spec != m.original {
		return true, engine.ErrRuntimeBusy
	}
	if err := reservation.ApplyTarget(m.target); err != nil {
		return true, err
	}
	t.usage.Window = t.live.RunTarget().Window
	t.usage.clearContext()
	t.usage.resetNotices()
	return true, nil
}
