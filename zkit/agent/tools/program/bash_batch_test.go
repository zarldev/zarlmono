package program_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func shellBatchSource(t *testing.T, enabled bool) (*program.Source, string) {
	t.Helper()
	root := t.TempDir()
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	reg := tools.NewRegistry()
	coderunner.RegisterStandardTools(reg, ws, nil)
	manifest := program.NewManifest(t.Context(), reg, program.Features{ForegroundBash: enabled, AnchorEdit: true})
	src, err := program.NewSource(reg, program.WithManifest(manifest))
	if err != nil {
		t.Fatal(err)
	}
	return src, root
}

func TestCallManyForegroundBashOrdersReadsAndCommands(t *testing.T) {
	src, _ := shellBatchSource(t, true)
	for tool := range src.Tools(t.Context()) {
		if spec := tool.Definition(); spec.Name == program.ToolName && !strings.Contains(spec.Description, "call_many runs the entire list in order") {
			t.Error("program description omitted ordered shell batches")
		}
	}
	const script = `
rs = call_many([
  {'name':'bash','args':{'command':'printf first > marker'}},
  {'name':'read','args':{'path':'marker'}},
  {'name':'bash','args':{'command':'printf second > marker'}},
  {'name':'read','args':{'path':'marker'}}])
emit(all([r['ok'] for r in rs]) and 'first' in rs[1]['data'] and 'second' in rs[3]['data'])`
	res, err := src.Execute(t.Context(), tools.ToolCall{ID: "ordered", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
	if err != nil || !res.Success {
		t.Fatalf("ordered calls: %v, %v", res, err)
	}
	got := res.Data.(program.Result)
	if got.Output != true || got.Stats.ToolCalls != 4 || got.Stats.ParallelBatches != 0 || len(res.Effects) != 2 {
		t.Fatalf("result=%+v effects=%d", got, len(res.Effects))
	}
}

func TestCallManyBashPreflight(t *testing.T) {
	const command = `{'name':'bash','args':{'command':'printf started > marker'}}`
	for _, tc := range []struct {
		name, last          string
		disabled, delegated bool
	}{
		{name: "disabled", disabled: true, last: command},
		{name: "delegated", delegated: true, last: command},
		{name: "background", last: `{'name':'bash','args':{'command':'true','background':True}}`},
		{name: "async shell", last: `{'name':'bash','args':{'command':'true &'}}`},
		{name: "edit stays single", last: `{'name':'edit','args':{}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, root := shellBatchSource(t, !tc.disabled)
			ctx := t.Context()
			if tc.delegated {
				ctx = taskscope.WithWorkMode(ctx, taskscope.WorkModes.IMPLEMENT)
			}
			script := `emit(call_many([` + command + `,` + tc.last + `]))`
			res, err := src.Execute(ctx, tools.ToolCall{ID: "blocked", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
			if err != nil || res.Success || res.Err == nil || res.Err.Kind != tools.Kinds.PERMISSION {
				t.Fatalf("expected preflight denial: %v, %v", res, err)
			}
			if _, err := os.Stat(filepath.Join(root, "marker")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("first shell must not start: %v", err)
			}
		})
	}
}

func TestCallManyBashCancellationStopsLaterDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var executed atomic.Int32
	inner := &fakeSource{tools: map[tools.ToolName]fakeTool{
		code.ToolNameBash: {spec: tools.ToolSpec{Name: code.ToolNameBash, AffectsWorkspace: true, Manifest: code.BashManifest()}, fn: func(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
			if tools.ToolUsageFromContext(ctx) != tools.ToolUsages.SINGLE {
				t.Error("shell acquired parallel batch usage")
			}
			executed.Add(1)
			cancel()
			return tools.Success(call.ID, "ok"), nil
		}},
	}}
	src, err := program.NewSource(inner, program.WithForegroundBash())
	if err != nil {
		t.Fatal(err)
	}
	const script = `emit(call_many([{'name':'bash','args':{'command':cmd}} for cmd in ['pwd','true']]))`
	res, err := src.Execute(ctx, tools.ToolCall{ID: "cancel", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
	if err != nil || res.Success || executed.Load() != 1 {
		t.Fatalf("executed %d calls, result=%v err=%v", executed.Load(), res, err)
	}
}
