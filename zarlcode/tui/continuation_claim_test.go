package tui_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Turn construction inspects provider wrappers after BEFORE is durable but
// before the parent scope binds. Cancel there without starting inference.
type cancelDuringSetup struct {
	*beforeProvider
	cancel context.CancelFunc
}

func (p cancelDuringSetup) Unwrap() llm.Provider {
	p.cancel()
	return p.beforeProvider
}

func TestContinuationReleasesUndispatchedClaim(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		cancelSetup, rejectRelease bool
	}{
		{name: "immediate"},
		{name: "retry after close", rejectRelease: true},
		{name: "canceled before bind", cancelSetup: true},
		{name: "retry canceled claim", cancelSetup: true, rejectRelease: true},
	} {
		t.Run(tc.name, func(t *testing.T) { checkClaimRelease(t, tc.cancelSetup, tc.rejectRelease) })
	}
}

func checkClaimRelease(t *testing.T, cancelSetup, rejectRelease bool) {
	t.Helper()
	ctx := t.Context()
	f := newBeforeFixture(t)
	f.provider.check = func(context.Context) {}
	settleRewindTurn(t, f, "first")
	f.ui.Update(tea.PasteMsg{Content: "unsent draft"})
	if err := f.ui.FlushSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.live.Close(ctx); err != nil {
		t.Fatal(err)
	}
	f.sink.Close()
	id := f.ui.SessionIdentity()
	s := engine.NewSettings(f.store, nil, nil, f.ws.Root())
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	provider := &beforeProvider{check: func(context.Context) { t.Fatal("provider dispatched") }}
	target := engine.TargetUpdate{Provider: provider, Spec: engine.ProviderSpec{Name: "openai", Model: "saved-model"}}
	if cancelSetup {
		target.Provider = cancelDuringSetup{beforeProvider: provider, cancel: cancel}
	} else if err := s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyMCPToolExposure, "invalid"); err != nil {
		t.Fatal(err)
	}
	c, err := engine.OpenContinuation(ctx, f.store, id, f.ws, target, engine.WithSettings(s))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.WithoutCancel(ctx)) })
	before := c.Restored()
	if rejectRelease {
		// Let BEFORE publish the second checkpoint, then reject its cleanup.
		if _, err := f.store.DB().ExecContext(ctx, `CREATE TRIGGER reject_release BEFORE UPDATE ON sessions
			WHEN (SELECT count(*) FROM session_checkpoints WHERE session_id = OLD.id) = 2
			BEGIN SELECT RAISE(ABORT, 'blocked release'); END`); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Continue(runCtx, "blocked"); err == nil {
		t.Fatal("setup unexpectedly succeeded")
	} else if cancelSetup && !errors.Is(err, context.Canceled) {
		t.Errorf("continue = %v, want cancellation", err)
	}
	if rejectRelease {
		if err := c.Close(ctx); err == nil {
			t.Fatal("close hid the failed claim release")
		}
		if _, err := f.store.DB().ExecContext(ctx, "DROP TRIGGER reject_release"); err != nil {
			t.Fatal(err)
		}
		if err := c.RetrySave(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.RetrySave(ctx); !errors.Is(err, engine.ErrRuntimeBusy) {
		t.Fatalf("retry after release: %v", err)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
	checkpoints, err := f.store.ListSessionCheckpoints(ctx, id)
	if err != nil || len(checkpoints) != 2 {
		t.Fatalf("expected a committed BEFORE: count=%d err=%v", len(checkpoints), err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store := reopenContinuationStore(t, f.storePath)
	reopened, err := engine.OpenContinuation(ctx, store, id, f.ws, target)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close(ctx)
	after := reopened.Restored()
	if !reflect.DeepEqual(before.ExactHead, after.ExactHead) || after.DraftText != "unsent draft" || !reflect.DeepEqual(before.Transcript.Entries(), after.Transcript.Entries()) {
		t.Fatal("undispatched claim changed the settled head or draft")
	}
}
