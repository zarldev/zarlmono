package program_test

import (
	"context"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestProgramSettledEffectEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, script    string
		cancel, success bool
	}{
		{"parallel order", `emit(call_many([{"name":"a"},{"name":"b"}]))`, false, true},
		{"script failure", `call("a");call("b");fail("stop")`, false, false},
		{"cancellation", `call("a");call("b");emit(None)`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			inner := &fakeSource{tools: map[tools.ToolName]fakeTool{}}
			for _, name := range []tools.ToolName{"a", "b"} {
				inner.tools[name] = fakeTool{spec: tools.ToolSpec{Name: name}, fn: func(_ context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
					if tc.cancel && name == "b" {
						cancel()
					}
					return tools.Success(call.ID, "partial", tools.NewProcessEffect(name.String(), 0)), nil
				}}
			}
			src, err := program.NewSource(inner, program.WithPolicy(func(tools.ToolSpec) bool { return true }))
			if err != nil {
				t.Fatal(err)
			}
			got, err := src.Execute(ctx, tools.ToolCall{ID: "outer", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": tc.script}})
			if err != nil || got.Success != tc.success || len(got.Effects) != 2 || len(got.AdmissionReferences) != 0 {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			for i, name := range []string{"a", "b"} {
				if got.Effects[i].Process == nil || got.Effects[i].Process.Command != name {
					t.Fatalf("effect %d out of order", i)
				}
			}
		})
	}
}
