package tui_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestManualCompactionTUIShutdownJoinsCanceledProviderAfterDeadline(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	f := manualTUIFixture(t, func(ctx context.Context) {
		if calls.Add(1) == 1 {
			close(entered)
			<-ctx.Done()
			close(canceled)
			<-release
		}
	})
	appCtx, cancelApp := context.WithCancel(t.Context())
	t.Cleanup(cancelApp)
	f.ui.SetApplicationContext(appCtx)
	command := f.ui.CompactNow()
	var workers sync.WaitGroup
	workers.Go(func() { _ = command() })
	var releaseOnce sync.Once
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancel()
		if err := f.ui.FlushSessionPersistence(ctx); err != nil {
			t.Error(err)
		}
		workers.Wait()
	})
	<-entered
	cancelApp()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.ui.FlushSessionPersistence(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled flush = %v", err)
	}
	<-canceled
	if reservation, err := f.live.ReserveTurn(); !errors.Is(err, engine.ErrRuntimeBusy) {
		if err == nil {
			reservation.Release()
		}
		t.Fatalf("timed-out flush abandoned active compaction: %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	retryCtx, retryCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer retryCancel()
	if err := f.ui.FlushSessionPersistence(retryCtx); err != nil {
		t.Fatalf("resumed shutdown = %v", err)
	}
	workers.Wait()
	assertManualSavedAndReleased(t, f, 1, int(calls.Load()))
}

func TestManualCompactionFinalCloseReleasesFailedSave(t *testing.T) {
	calls := 0
	f := manualTUIFixture(t, func(context.Context) { calls++ })
	failManualSave(t, f)
	result := f.ui.CompactNow()()
	f.applyEvents()
	_, save := f.ui.Update(result)
	driveBeforeCommand(f, save)
	initial := calls
	ctx := t.Context()
	if err := f.ui.CloseSessionPersistence(ctx); err == nil {
		t.Fatal("terminal close reported a failed save as durable")
	}
	if initial == 0 || calls != initial {
		t.Fatalf("helper calls before=%d after=%d", initial, calls)
	}
	_, pending, err := f.live.RecordedHistoryWithAccountingBatch(f.ui.SessionIdentity())
	if err != nil || len(pending.Manual) == 0 {
		t.Fatalf("failed save lost pending evidence: %v", err)
	}
	if err := f.live.Close(ctx); err != nil {
		t.Fatalf("runner still reserved after final cleanup: %v", err)
	}
}

type invalidManualCostProvider struct{ calls int }

func (*invalidManualCostProvider) Name() string { return "openai" }

func (p *invalidManualCostProvider) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	p.calls++
	return func(yield func(llm.CompletionChunk, error) bool) {
		yield(llm.CompletionChunk{
			Content: "summary", FinishReason: llm.FinishReasons.STOP,
			Execution: &llm.ExecutionObservation{ReportedCost: llm.ReportedCost{Reported: true, Currency: "USD", Amount: -1}},
		}, nil)
	}
}

func TestManualCompactionInvalidCostDoesNotOfferRetry(t *testing.T) {
	f := manualTUIFixture(t, func(context.Context) { t.Fatal("unexpected provider") })
	p := &invalidManualCostProvider{}
	f.live.SetProviderSpec(p, engine.ProviderSpec{Name: "openai", Model: "saved-model"})
	result := f.ui.CompactNow()()
	f.applyEvents()
	_, save := f.ui.Update(result)
	driveBeforeCommand(f, save)
	if retry := f.ui.RetryManualCompactionSave(); retry != nil {
		t.Error("unchanged invalid evidence should not be retried")
	}
	if err := f.ui.CloseSessionPersistence(t.Context()); !errors.Is(err, engine.ErrInvalidRecordedSessionManualAccounting) {
		t.Fatalf("terminal save error = %v", err)
	}
	if p.calls != 1 {
		t.Fatalf("got %d provider calls, want 1", p.calls)
	}
}
