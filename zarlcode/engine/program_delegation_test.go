package engine_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestDelegatedProgramSurface(t *testing.T) {
	for _, mode := range []taskscope.WorkMode{taskscope.WorkModes.EXPLORE, taskscope.WorkModes.VERIFY, taskscope.WorkModes.IMPLEMENT} {
		for _, plan := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/plan=%t", mode.String(), plan), func(t *testing.T) {
				ctx := taskscope.WithWorkMode(t.Context(), mode)
				reg := tools.NewRegistry()
				var allowed, denied atomic.Int32
				for _, name := range []tools.ToolName{"read", "bash", "write", "agent_spawn", "computer_act", "remote_unknown"} {
					spec := tools.ToolSpec{Name: name}
					if name == "read" {
						spec.Manifest = tools.ReadManifest(tools.ToolKinds.FILESYSTEM)
					}
					if err := reg.Register(tools.New(spec, func(ctx context.Context, _ struct{}) (string, error) {
						if name != "read" || taskscope.WorkModeFrom(ctx) != mode {
							denied.Add(1)
						} else {
							allowed.Add(1)
						}
						return "ok", nil
					})); err != nil {
						t.Fatal(err)
					}
				}
				src, err := program.NewSource(engine.NewModeFilteredSource(reg, func() bool { return plan }), program.WithManifest(program.NewManifest(ctx, reg, program.Features{})))
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"bash", "write", "agent_spawn", "computer_act", "remote_unknown"} {
					script := fmt.Sprintf(`emit(call_many([{"name":"read"},{"name":%q}]))`, name)
					result, err := src.Execute(ctx, tools.ToolCall{ID: "reject", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
					if err != nil || result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.PERMISSION {
						t.Fatalf("%s: %+v, %v", name, result, err)
					}
				}
				result, err := src.Execute(ctx, tools.ToolCall{ID: "control", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": `emit(call_many([{"name":"read"},{"name":"read"}]))`}})
				if err != nil || !result.Success || denied.Load() != 0 || allowed.Load() != 2 {
					t.Fatalf("read=%d denied=%d result=%+v err=%v", allowed.Load(), denied.Load(), result, err)
				}
			})
		}
	}
}
