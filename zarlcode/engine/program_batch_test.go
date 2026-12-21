package engine_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestProgramMixedBatchDoesNotReachPlanHandlers(t *testing.T) {
	for _, parallel := range []int{1, 4} {
		for _, tc := range []struct {
			name       string
			spec       tools.ToolSpec
			singleOnly bool
		}{
			{"shell", tools.ToolSpec{Name: "bash", AffectsWorkspace: true}, false},
			{"exclusive", tools.ToolSpec{Name: "grep", DispatchBarrier: true}, false},
			{"write access", tools.ToolSpec{Name: "grep", WorkspaceAccess: tools.WorkspaceAccesses.WRITE}, false},
			{"single only", tools.ToolSpec{Name: "grep"}, true},
		} {
			for _, first := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/parallel=%d/first=%t", tc.name, parallel, first), func(t *testing.T) {
					var calls atomic.Int32
					reg := tools.NewRegistry()
					for _, spec := range []tools.ToolSpec{{Name: "update_plan"}, tc.spec} {
						if err := reg.Register(tools.New(spec, func(context.Context, struct{}) (string, error) { calls.Add(1); return "ran", nil })); err != nil {
							t.Fatal(err)
						}
					}
					guarded := engine.NewModeFilteredSource(reg, func() bool { return true })
					src, err := program.NewSource(guarded, program.WithLimits(program.Limits{MaxParallelCalls: parallel}), program.WithExposure(func(spec tools.ToolSpec) tools.Exposure {
						return tools.Exposure{Direct: true, Call: true, Batch: spec.Name == "update_plan" || !tc.singleOnly}
					}))
					if err != nil {
						t.Fatal(err)
					}
					a, b := "update_plan", tc.spec.Name.String()
					if first {
						a, b = b, a
					}
					script := fmt.Sprintf(`emit(call_many([{"name":%q},{"name":%q}]))`, a, b)
					res, err := src.Execute(t.Context(), tools.ToolCall{ID: "outer", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
					if err != nil || res.Success || res.Err == nil || res.Err.Kind != tools.Kinds.PERMISSION || calls.Load() != 0 {
						t.Fatalf("calls=%d result=%+v err=%v", calls.Load(), res, err)
					}
				})
			}
		}
	}
}

func TestProgramDefaultExposure(t *testing.T) {
	for _, spec := range []tools.ToolSpec{{Name: "read", DispatchBarrier: true}, {Name: "grep", WorkspaceAccess: tools.WorkspaceAccesses.WRITE}, {Name: "mcp_unknown"}, {Name: "bash"}, {Name: "update_plan"}, {Name: "computer_act"}} {
		if got := coderunner.ProgramExposure(spec); got != (tools.Exposure{Direct: true}) {
			t.Errorf("%s exposure=%+v", spec.Name, got)
		}
	}
}
