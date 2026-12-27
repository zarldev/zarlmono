package tui_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/db"
)

// Stop the UI after execution has returned, before Update can schedule the
// full save. Delivery to the sink alone must not advance the recovery head.
func interruptedChildTurn(t *testing.T) (*beforeFixture, []tea.Msg) {
	t.Helper()
	f, sink := newLateChildFixture(t, true)
	driveBeforeCommand(f, f.ui.Submit("protected child prompt"))
	f.sink.Drain()
	f.mu.Lock()
	events := f.events
	f.events = nil
	f.mu.Unlock()
	if len(events) < 2 || !sink.childLate.Load() || len(pendingChildren(t, f)) != 1 {
		t.Fatal("expected pending evidence from one child settled after the root")
	}
	return f, events
}

func TestShutdownInterruptedTurnAccounting(t *testing.T) {
	for _, tc := range []struct {
		name        string
		applyEvents bool
		retry       bool
	}{
		{name: "no events applied"},
		{name: "held completion marker", applyEvents: true},
		{name: "child insert rollback and retry", applyEvents: true, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f, events := interruptedChildTurn(t)
			if tc.applyEvents {
				for _, event := range events[:len(events)-1] {
					f.ui.Update(event)
				}
			}
			id := f.ui.SessionIdentity()
			before, err := f.store.GetSessionResumeState(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if text, err := draft.Decode(before.Session.PendingJSON); err != nil || text != "protected child prompt" {
				t.Fatal("missing BEFORE draft", err)
			}
			history, batch, err := f.live.RecordedHistoryWithAccountingBatch(id)
			if err != nil || len(batch.Roots) != 1 || len(batch.Children) != 1 {
				t.Fatal("missing root or child accounting", err)
			}
			if tc.retry {
				if _, err := f.store.DB().ExecContext(ctx, `CREATE TRIGGER reject_child BEFORE INSERT ON session_child_provider_accounting BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
					t.Fatal(err)
				}
				if err := f.ui.FlushSessionPersistence(ctx); err == nil {
					t.Fatal("shutdown hid accounting failure")
				}
				if _, err := f.store.GetSessionProviderAccounting(ctx, id, batch.Roots[0].RequestBatchID); !errors.Is(err, db.ErrNotFound) {
					t.Fatal("root escaped rollback", err)
				}
				if _, pending, err := f.live.RecordedHistoryWithAccountingBatch(id); err != nil || !reflect.DeepEqual(pending, batch) {
					t.Fatal("rollback acknowledged pending evidence", err)
				}
				if _, err := f.store.DB().ExecContext(ctx, `DROP TRIGGER reject_child`); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := f.ui.FlushSessionPersistence(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if _, cmd := f.ui.Update(events[len(events)-1]); cmd != nil {
				t.Fatal("late marker started another save")
			}
			reopened, err := db.Open(ctx, f.storePath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			rows := durableChildren(t, reopened, id)
			if len(rows) != 1 || !reflect.DeepEqual(rows[0].Accounting, batch.Children[0]) {
				t.Fatalf("durable child rows = %d, want one unchanged report", len(rows))
			}
			root, err := reopened.GetSessionProviderAccounting(ctx, id, batch.Roots[0].RequestBatchID)
			if err != nil || !reflect.DeepEqual(root.Accounting, batch.Roots[0]) {
				t.Fatal("incorrect durable root", err)
			}
			remaining, pending, err := f.live.RecordedHistoryWithAccountingBatch(id)
			if err != nil || len(pending.Roots)+len(pending.Children) != 0 || !reflect.DeepEqual(remaining, history) {
				t.Fatal("shutdown must acknowledge accounting only", err)
			}
			after, err := reopened.GetSessionResumeState(ctx, id)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("interrupted turn changed the paired head or draft", err)
			}
		})
	}
}

func TestShutdownInterruptedTurnRejectsForeignWriter(t *testing.T) {
	f, _ := interruptedChildTurn(t)
	id := f.ui.SessionIdentity()
	if err := f.store.RenameSession(t.Context(), id, "foreign"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.ui.FlushSessionPersistence(t.Context()); !errors.Is(err, db.ErrCheckpointConflict) {
			t.Fatalf("shutdown after foreign write: %v", err)
		}
	}
	if len(durableChildren(t, f.store, id)) != 0 || len(pendingChildren(t, f)) != 1 {
		t.Fatal("conflicting save committed or acknowledged child evidence")
	}
}

// Simulate an event producer that returns without publishing the root outcome.
type interruptedTerminalSink struct{ *teasink.Sink }

func (s interruptedTerminalSink) OnConversationEnded(ctx context.Context, event runner.ConversationEnded) {
	if event.Depth > 0 {
		s.Sink.OnConversationEnded(ctx, event)
	}
}

func TestShutdownInterruptedTurnMissingTerminal(t *testing.T) {
	f := newBeforeFixture(t)
	f.provider.check = func(context.Context) {}
	live := engine.NewLiveRunner(f.provider, f.ws, "saved-model", engine.WithLiveSink(interruptedTerminalSink{f.sink}))
	live.SetProviderSpec(f.provider, engine.ProviderSpec{Name: "openai", Model: "saved-model"})
	t.Cleanup(func() {
		if err := live.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	f.ui.SetLiveRunner(live)
	driveBeforeCommand(f, f.ui.Submit("missing terminal"))
	id := f.ui.SessionIdentity()
	_, batch, err := live.RecordedHistoryWithAccountingBatch(id)
	if err != nil || len(batch.Roots) != 1 {
		t.Fatal("turn did not execute", err)
	}
	for range 2 {
		if err := f.ui.FlushSessionPersistence(t.Context()); err == nil {
			t.Fatal("shutdown reported success without a terminal outcome")
		}
	}
	if _, err := f.store.GetSessionProviderAccounting(t.Context(), id, batch.Roots[0].RequestBatchID); err != nil {
		t.Fatal("unknown outcome discarded measured evidence", err)
	}
}
