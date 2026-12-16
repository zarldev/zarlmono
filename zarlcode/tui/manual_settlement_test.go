package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

type manualStream struct {
	calls int
	fail  bool
}

func (*manualStream) Name() string { return "openai" }
func (p *manualStream) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		p.calls++
		if !yield(llm.CompletionChunk{Content: "summary", UsageReported: true, Usage: llm.Usage{PromptTokens: 11, CompletionTokens: 2, TotalTokens: 13}}, nil) {
			return
		}
		if p.fail {
			yield(llm.CompletionChunk{}, errors.New("scripted summary failure"))
		}
	}
}

func TestManualSettlementReopen(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail bool
	}{{"success", false}, {"partial failure", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := manualTUIFixture(t, func(context.Context) { t.Fatal("wrong provider") })
			p := &manualStream{fail: tc.fail}
			f.live.SetProviderSpec(p, engine.ProviderSpec{Name: "openai", Model: "saved-model"})
			id := f.ui.SessionIdentity()
			before := f.live.ContextSnapshot()
			base := f.ui.UsageSnapshot()
			failManualSave(t, f)
			msg := f.ui.CompactNow()()
			_, save := f.ui.Update(msg)
			driveBeforeCommand(f, save)
			_, pending, err := f.live.RecordedHistoryWithAccountingBatch(id)
			if err != nil || len(pending.Manual) != 1 {
				t.Fatalf("pending rows=%d: %v", len(pending.Manual), err)
			}
			allowManualSave(t, f)
			driveBeforeCommand(f, f.ui.RetryManualCompactionSave())
			f.ui.Update(msg)
			f.applyEvents()
			after := f.live.ContextSnapshot()
			if reflect.DeepEqual(before, after) != tc.fail {
				t.Fatal("context must change only after success")
			}
			usage := f.ui.UsageSnapshot()
			if usage.In != base.In+11 || usage.Out != base.Out+2 || usage.Turns != base.Turns {
				t.Fatalf("unexpected usage delta: %d/%d", usage.In-base.In, usage.Out-base.Out)
			}
			if err := f.live.Close(ctx); err != nil {
				t.Fatal(err)
			}
			f.sink.Close()
			if err := f.store.Close(); err != nil {
				t.Fatal(err)
			}
			store := reopenContinuationStore(t, f.storePath)
			rows, err := store.ListSessionManualProviderAccounting(ctx, id, 0, 10)
			if err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0].Accounting, pending.Manual[0]) {
				t.Fatalf("manual charge changed or duplicated: rows=%d: %v", len(rows), err)
			}
			state, err := store.GetSessionResumeState(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := engine.PrepareSavedSession(state, id, f.ws.Root())
			if err != nil {
				t.Fatal(err)
			}
			var durable engine.SessionUsageSnapshot
			if err := json.Unmarshal(state.Session.LastUsageJSON, &durable); err != nil || durable.In != usage.In || durable.Out != usage.Out {
				t.Fatalf("durable totals differ: %v", err)
			}
			if p.calls != 1 || !reflect.DeepEqual(prepared.Snapshot().Context, after) {
				t.Fatalf("reopen lost context or reinvoked provider: calls=%d", p.calls)
			}
		})
	}
}

func TestManualSettlementStaleHead(t *testing.T) {
	calls := 0
	f := manualTUIFixture(t, func(context.Context) { calls++ })
	id := f.ui.SessionIdentity()
	command := f.ui.CompactNow()
	if err := f.store.RenameSession(t.Context(), id, "foreign"); err != nil {
		t.Fatal(err)
	}
	_, save := f.ui.Update(command())
	driveBeforeCommand(f, save)
	if cmd := f.ui.RetryManualCompactionSave(); cmd != nil {
		t.Fatal("foreign head was retryable")
	}
	if err := f.ui.FlushSessionPersistence(t.Context()); !errors.Is(err, db.ErrCheckpointConflict) {
		t.Fatalf("flush=%v", err)
	}
	rows, err := f.store.ListSessionManualProviderAccounting(t.Context(), id, 0, 10)
	if err != nil || len(rows) != 0 || calls != 1 {
		t.Fatalf("stale commit rows=%d calls=%d err=%v", len(rows), calls, err)
	}
	_, batch, err := f.live.RecordedHistoryWithAccountingBatch(id)
	if err != nil || len(batch.Manual) != 1 {
		t.Fatalf("lost evidence: %v", err)
	}
}
