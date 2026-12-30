package session_test

import (
	"context"
	"slices"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestPlanProjectionReplacesTypedSteps(t *testing.T) {
	updates := []string{
		`{"plan":[{"step":"Previous checklist","status":"pending"}]}`,
		`{"plan":[{"step":"Read **notes**","status":"completed"},{"step":"Review results","status":"pending"},{"step":"Write summary","status":"in_progress"}]}`,
		`{"plan":[]}`,
	}
	cfg := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			if len(updates) == 0 {
				yield(llm.CompletionChunk{Content: "Checklist updated."}, nil)
				return
			}
			fn := llm.ToolCallFunction{Name: "update_plan", Arguments: updates[0]}
			updates = updates[1:]
			yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "plan", Type: "function", Function: fn}}}, nil)
		}
	})
	var th session.Thread
	t.Cleanup(th.Close)
	if !th.Send(t.Context(), cfg, "Update the checklist.") {
		t.Fatal("checklist request not started")
	}
	settle(t, &th)

	want := []code.PlanStep{
		{Text: "Read **notes**", Status: code.StepStatuses.COMPLETED},
		{Text: "Review results", Status: code.StepStatuses.PENDING},
		{Text: "Write summary", Status: code.StepStatuses.INPROGRESS},
	}
	if got := slices.Collect(th.PlanSteps()); !slices.Equal(got, want) {
		t.Fatalf("steps = %v, want latest valid replacement %v", got, want)
	}
	if done, total := th.PlanProgress(); done != 1 || total != len(want) || th.ActivePlanSteps() != 1 {
		t.Fatalf("progress = %d/%d, %d active; want 1/3, 1 active", done, total, th.ActivePlanSteps())
	}
	ids, _, failed := th.PlanActivity()
	if len(ids) != 3 || !slices.IsSorted(ids) || !failed {
		t.Fatalf("operation log = %v, latest failed = %v; want three ordered operations ending in failure", ids, failed)
	}
	for i, id := range ids {
		if call := th.Tool(id); !call.Done || (call.Failure != "") != (i == 2) {
			t.Fatalf("operation %d not settled with expected outcome: %+v", id, call)
		}
	}
}
