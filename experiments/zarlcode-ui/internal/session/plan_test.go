package session_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestPlanningStaysInPlan(t *testing.T) {
	calls := []llm.ToolCallFunction{
		{Name: "update_plan", Arguments: `{"plan":[{"step":"inspect the fixture","status":"in_progress"}]}`},
		{Name: "save_plan", Arguments: `{"name":"fixture","content":"# Desktop"}`},
		{Name: "save_plan_append", Arguments: `{"name":"fixture","content":"\n- example"}`},
	}
	count := 0
	cfg := setup(t, func(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			if count < len(calls) {
				fn := calls[count]
				count++
				yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: fn.Name, Type: "function", Function: fn}}}, nil)
				return
			}
			yield(llm.CompletionChunk{Content: "Plan ready."}, nil)
		}
	})
	var th session.Thread
	t.Cleanup(th.Close)
	th.Send(t.Context(), cfg, "Plan the work, save the fixture plan, then append a step.")
	settle(t, &th)
	ids, _, failed := th.PlanActivity()
	if len(ids) != 3 || failed || !strings.Contains(th.Plan(), "inspect the fixture") {
		t.Fatalf("plan %q, operations %v, failed=%v", th.Plan(), ids, failed)
	}
	for _, id := range ids {
		if call := th.Tool(id); !call.Done || call.Failure != "" {
			t.Fatalf("plan operation %s: %s", call.Name, call.Failure)
		}
	}
	if th.LatestCall() != 0 || th.Len() != 2 {
		t.Fatalf("planning leaked into chat (%d blocks) or live inspector", th.Len())
	}
}
