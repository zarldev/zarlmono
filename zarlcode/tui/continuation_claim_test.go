package tui_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

// A setup rejection follows the same undispatched return as cancellation
// between the BEFORE receipt and admission. No runner terminal event exists.
func TestContinuationReleasesUndispatchedClaim(t *testing.T) {
	t.Run("immediate", func(t *testing.T) { checkClaimRelease(t, false) })
	t.Run("retry after close", func(t *testing.T) { checkClaimRelease(t, true) })
}

func checkClaimRelease(t *testing.T, rejectRelease bool) {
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
	if err := s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyMCPToolExposure, "invalid"); err != nil {
		t.Fatal(err)
	}
	provider := &beforeProvider{check: func(context.Context) { t.Fatal("provider dispatched") }}
	target := engine.TargetUpdate{Provider: provider, Spec: engine.ProviderSpec{Name: "openai", Model: "saved-model"}}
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
	if err := c.Continue(ctx, "blocked"); err == nil {
		t.Fatal("setup unexpectedly succeeded")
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
