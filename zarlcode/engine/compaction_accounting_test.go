package engine_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/compact"
	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

type manualAccountingSink struct {
	runner.NopSink
	events []runner.CompactionSettled
}

func (s *manualAccountingSink) OnCompactionSettled(_ context.Context, e runner.CompactionSettled) {
	s.events = append(s.events, e)
}

func TestManualCompactionSettlesFailedInference(t *testing.T) {
	var cache engine.ContextCache
	cache.Restore([]llm.Message{{Role: llm.RoleUser, Content: "keep this"}})
	// Restore repairs legacy inputs itself. Simulate a live incomplete tool
	// exchange after restore so compactNow actually has a repair to make.
	_, setupErr := cache.Compact(t.Context(), compact.Func(func(_ context.Context, history []llm.Message, _ int) (compact.Result, error) {
		return compact.Result{History: append(history, llm.Message{Role: llm.RoleTool, Content: "unpaired result"})}, nil
	}), nil)
	if setupErr != nil {
		t.Fatal(setupErr)
	}
	original := cache.Snapshot()
	failure := errors.New("provider interrupted")
	sink := &manualAccountingSink{}
	_, err := cache.Compact(t.Context(), compact.Func(func(_ context.Context, history []llm.Message, _ int) (compact.Result, error) {
		if len(history) != 1 || len(original) != 2 {
			t.Fatal("expected a repaired working copy")
		}
		return compact.Result{Inference: &compact.Inference{Provider: "other", Model: "small", Usage: &llm.Usage{PromptTokens: 10}}}, failure
	}), sink)
	if !errors.Is(err, failure) || len(sink.events) != 1 || !errors.Is(sink.events[0].Err, failure) {
		t.Fatalf("err=%v events=%+v", err, sink.events)
	}
	if sink.events[0].TaskID != "manual-compact" || sink.events[0].Inference.Usage.PromptTokens != 10 {
		t.Fatalf("event=%+v", sink.events[0])
	}
	if !reflect.DeepEqual(cache.Snapshot(), original) {
		t.Fatal("failed compaction changed history")
	}
}

func (*manualAccountingSink) DiffEvent(diffrecorder.DiffEvent) {}
func (*manualAccountingSink) PlanUpdated(string, code.Plan)    {}

func TestCompactNowModelOnlyUsesActiveModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	settings := newMCPSettings(t)
	setMCPSetting(t, settings, prefs.KeyCompactProvider, "(active)")
	setMCPSetting(t, settings, prefs.KeyCompactModel, "summary-override")
	setMCPSetting(t, settings, prefs.KeyCompactEngine, "summary")
	calls := 0
	provider := modeProvider(func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		calls++
		return modeCalls()
	})
	sink := &manualAccountingSink{}
	live := modeLive(t, t.TempDir(), provider, engine.WithSettings(settings), engine.WithLiveSink(sink))
	var history []llm.Message
	for range 7 {
		history = append(history, llm.Message{Role: llm.RoleUser, Content: "question"}, llm.Message{Role: llm.RoleAssistant, Content: "answer"})
	}
	live.RestoreContext(history)
	result, err := live.CompactNow(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if result.Engine != "summary" || calls != 1 || len(sink.events) != 1 {
		t.Fatalf("result=%+v calls=%d events=%+v", result, calls, sink.events)
	}
	e := sink.events[0]
	if e.TaskID != "manual-compact" || e.Err != nil || e.Inference.Provider != provider.Name() || e.Inference.Model != "fixture" {
		t.Fatalf("settlement = %+v", e)
	}
}
