package tui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func settledContinuation(t *testing.T, provider llm.Provider) (*beforeFixture, *engine.Continuation) {
	t.Helper()
	ctx := t.Context()
	f := newBeforeFixture(t)
	f.provider.check = func(context.Context) {}
	f.live.SetLimits(5120, 8, 4, 1)
	f.live.SetContextWindow(128000)
	settleRewindTurn(t, f, "first")
	if err := f.ui.FlushSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.live.Close(ctx); err != nil {
		t.Fatal(err)
	}
	f.sink.Close()
	target := engine.TargetUpdate{Provider: provider, Spec: engine.ProviderSpec{Name: "openai", Model: "saved-model"}}
	c, err := engine.OpenContinuation(ctx, f.store, f.ui.SessionIdentity(), f.ws, target, func(l *engine.LiveRunner) {
		l.SetLimits(0, 6, 3, 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.WithoutCancel(ctx)) })
	return f, c
}

func TestContinuationCloseRetainsFailedSettlement(t *testing.T) {
	ctx := t.Context()
	entered, release := make(chan struct{}), make(chan struct{})
	calls := 0
	p := &beforeProvider{err: context.Canceled, check: func(context.Context) {
		calls++
		close(entered)
		<-release
	}}
	f, c := settledContinuation(t, p)
	result := make(chan error, 1)
	go func() { result <- c.Continue(ctx, "interrupt") }()
	select {
	case err := <-result:
		t.Fatalf("dispatch: %v", err)
	case <-entered:
	}
	defer func() {
		if release != nil {
			close(release)
			<-result
		}
	}()
	if _, err := f.store.DB().ExecContext(ctx, `CREATE TRIGGER reject_close BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT,'blocked final save'); END`); err != nil {
		t.Fatal(err)
	}
	deadline, stop := context.WithCancel(ctx)
	stop()
	if err := c.Close(deadline); !errors.Is(err, context.Canceled) {
		t.Fatalf("close before join: %v", err)
	}
	if err := c.RetrySave(ctx); !errors.Is(err, engine.ErrRuntimeBusy) {
		t.Fatalf("retry during dispatch: %v", err)
	}
	close(release)
	err := <-result
	release = nil
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "blocked final save") {
		t.Fatalf("execution and settlement: %v", err)
	}
	if err := c.Close(ctx); err == nil || !strings.Contains(err.Error(), "blocked final save") {
		t.Fatalf("close hid pending row: %v", err)
	}
	if _, err := f.store.DB().ExecContext(ctx, "DROP TRIGGER reject_close"); err != nil {
		t.Fatal(err)
	}
	if err := c.Continue(ctx, "again"); !errors.Is(err, engine.ErrRuntimeBusy) {
		t.Fatalf("redispatch after close: %v", err)
	}
	if err := c.RetrySave(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store := reopenContinuationStore(t, f.storePath)
	id := f.ui.SessionIdentity()
	state, err := store.GetSessionResumeState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.PrepareSavedSession(state, id, f.ws.Root())
	if err != nil || calls != 1 || prepared.Snapshot().ExactHead.PendingCheckpointID != "" {
		t.Fatalf("unsettled after retry: calls=%d err=%v", calls, err)
	}
}
