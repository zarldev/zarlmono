package engine_test

import (
	"context"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
)

func recordedAccountingStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(t.Context(), t.TempDir()+"/accounting.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	initializeControlSession(t, store, "session")
	return store
}

type childCaptureSink struct {
	runner.NopSink
	mu sync.Mutex
}

func (*childCaptureSink) DiffEvent(diffrecorder.DiffEvent) {}
func (*childCaptureSink) PlanUpdated(string, code.Plan)    {}
func (s *childCaptureSink) OnProviderAttemptSettled(_ context.Context, e runner.ProviderAttemptSettled) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Depth > 0 {
		if e.Usage != nil {
			e.Usage.TotalTokens = 99999
		}
		if e.RateCard != nil {
			e.RateCard.Currency = "MUTATED"
		}
		if e.Execution != nil {
			e.Execution.ReportedCost.Amount = 99999
		}
	}
}

type recordedAccountingProvider func(context.Context, llm.CompletionRequest) llm.CompletionStream

func (p recordedAccountingProvider) Complete(ctx context.Context, request llm.CompletionRequest) llm.CompletionStream {
	return p(ctx, request)
}
func (recordedAccountingProvider) Name() string { return "openai" }

type blockingAccountingSink struct {
	runner.NopSink
	entered chan struct{}
	release chan struct{}
}

func (*blockingAccountingSink) DiffEvent(diffrecorder.DiffEvent) {}
func (*blockingAccountingSink) PlanUpdated(string, code.Plan)    {}
func (s *blockingAccountingSink) OnProviderAttemptSettled(ctx context.Context, event runner.ProviderAttemptSettled) {
	event.Usage.TotalTokens = 999
	event.PricingUsage.Input.WritesByLifetime[0].Quantity.Tokens = 999
	event.RateCard.Reference.Revision = "sink mutation"
	event.RateCard.CacheWrites[0].Rate.PerMillionTokens = 999
	event.Execution.ReportedCost.Amount = 999
	close(s.entered)
	select {
	case <-s.release:
	case <-ctx.Done():
	}
}

func childSpawnChunk(arguments ...string) llm.CompletionChunk {
	calls := make([]llm.ToolCall, len(arguments))
	for i, args := range arguments {
		calls[i] = llm.ToolCall{ID: string(rune('a' + i)), Type: "function", Function: llm.ToolCallFunction{Name: "agent_spawn", Arguments: args}}
	}
	return llm.CompletionChunk{ToolCalls: calls, FinishReason: llm.FinishReasons.TOOLCALLS}
}
