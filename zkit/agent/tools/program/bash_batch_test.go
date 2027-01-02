package program_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/options"
)

func shellBatchSource(t *testing.T, enabled bool, opts ...options.Option[program.Source]) (*program.Source, string) {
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
	src, err := program.NewSource(reg, append([]options.Option[program.Source]{program.WithManifest(manifest)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return src, root
}

func TestProgramShellExampleFollowsCapability(t *testing.T) {
	for _, tc := range []struct {
		name              string
		enabled, read     bool
		budget, wantCalls int
	}{
		{name: "mixed", enabled: true, read: true, budget: 3, wantCalls: 3},
		{name: "no read", enabled: true, budget: 3, wantCalls: 2},
		{name: "two calls", enabled: true, read: true, budget: 2, wantCalls: 2},
		{name: "one call", enabled: true, read: true, budget: 1},
		{name: "disabled", read: true, budget: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			ws, err := code.NewWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ws.Close() })
			reg := tools.NewRegistry(code.NewBashTool(ws))
			if tc.read {
				if err := reg.Register(code.NewReadTool(ws)); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module fixture\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			manifest := program.NewManifest(t.Context(), reg, program.Features{ForegroundBash: tc.enabled})
			limits := program.Limits{MaxToolCalls: tc.budget, MaxParallelCalls: tc.budget, Timeout: 90 * time.Second}
			src, err := program.NewSource(reg, program.WithManifest(manifest), program.WithLimits(limits))
			if err != nil {
				t.Fatal(err)
			}
			var description string
			for tool := range src.Tools(t.Context()) {
				if spec := tool.Definition(); spec.Name == program.ToolName {
					description = spec.Description
				}
			}
			if !strings.Contains(description, "results stay in input order") || !strings.Contains(description, "check ok") {
				t.Fatal("missing result ordering or dependency guidance")
			}
			if !strings.Contains(description, "90s shared wall time") {
				t.Fatalf("missing configured shared deadline: %s", description)
			}
			for _, phrase := range []string{"- bash(", "call_many runs the entire list in order", "[exit 0]", "no timeout", "standalone bash"} {
				if strings.Contains(description, phrase) != tc.enabled {
					t.Fatalf("unexpected shell guidance for %s: %s", tc.name, description)
				}
			}
			_, example, found := strings.Cut(description, "Ordered batch example:\n")
			if found != (tc.wantCalls > 0) || strings.Contains(description, "'name':'bash'") != found {
				t.Fatalf("example disagrees with roster or budget: %s", description)
			}
			if !found {
				return
			}
			script, _, _ := strings.Cut(example, "\nMax ")
			if strings.Count(script, "call_many(") != 1 || strings.Count(script, "'name':'bash'") != 2 {
				t.Fatalf("want two shell checks in one batch: %s", script)
			}
			res, err := src.Execute(t.Context(), tools.ToolCall{ID: "example", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
			if err != nil || !res.Success {
				t.Fatalf("shell example: %v, %v", res, err)
			}
			got := res.Data.(program.Result)
			output := got.Output.([]any)
			if len(output) != tc.wantCalls || got.Stats.ToolCalls != tc.wantCalls || got.Stats.ParallelBatches != 0 {
				t.Fatalf("want %d ordered calls, got %+v", tc.wantCalls, got)
			}
			for _, index := range []int{0, len(output) - 1} {
				text, ok := output[index].(string)
				if !ok || !strings.HasSuffix(strings.TrimSpace(text), "[exit 0]") {
					t.Fatalf("command %d: %v", index, output[index])
				}
			}
			if tc.wantCalls == 3 {
				read := output[1].(map[string]any)
				if read["name"] != "read" || read["ok"] != true || !strings.Contains(read["data"].(string), "module fixture") {
					t.Fatalf("missing interleaved read: %v", read)
				}
			}
		})
	}
}

func TestCallManyShellExitIsSeparateFromToolSuccess(t *testing.T) {
	src, _ := shellBatchSource(t, true)
	const script = `
rs = call_many([{'name':'bash','args':{'command':cmd}} for cmd in ['exit 7', 'pwd']])
emit(rs[0]['ok'] and rs[0]['data'].strip().endswith('[exit 7]') and rs[1]['ok'] and rs[1]['data'].strip().endswith('[exit 0]'))`
	res, err := src.Execute(t.Context(), tools.ToolCall{ID: "status", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
	if err != nil || !res.Success || res.Data.(program.Result).Output != true {
		t.Fatalf("expected both command statuses in order: %v, %v", res, err)
	}
}

func TestCallManyForegroundBashOrdersReadsAndCommands(t *testing.T) {
	src, _ := shellBatchSource(t, true)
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

func TestProgramPreflightsBashTimeoutAgainstSharedBudget(t *testing.T) {
	const mark = `printf ran > marker`
	for _, tc := range []struct {
		name   string
		limit  time.Duration
		script string
		want   string
	}{
		{
			name:   "single call default budget",
			script: `emit(call('bash', {'command':'` + mark + `', 'timeout_seconds':180}))`,
			want:   "timeout_seconds=180 exceeds the shared program budget of 60s",
		},
		{
			name:   "bash builtin custom fractional budget",
			limit:  2500 * time.Millisecond,
			script: `emit(bash('` + mark + `', timeout_seconds=3))`,
			want:   "timeout_seconds=3 exceeds the shared program budget of 2.5s",
		},
		{
			name:  "later ordered call rejects entire batch",
			limit: 10 * time.Second,
			script: `emit(call_many([
{'name':'bash', 'args':{'command':'` + mark + `'}},
{'name':'read', 'args':{'path':'marker'}},
{'name':'bash', 'args':{'command':'pwd', 'timeout_seconds':11.0}}]))`,
			want: "timeout_seconds=11 exceeds the shared program budget of 10s",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, root := shellBatchSource(t, true, program.WithLimits(program.Limits{Timeout: tc.limit}))
			res, err := src.Execute(t.Context(), tools.ToolCall{ID: "blocked", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": tc.script}})
			if err != nil || res.Success || res.Err == nil || res.Err.Kind != tools.Kinds.BUDGET {
				t.Fatalf("expected timeout budget rejection: %v, %v", res, err)
			}
			if !strings.Contains(res.Error, tc.want) || !strings.Contains(res.Error, "use standalone bash") {
				t.Fatalf("missing actionable deadline diagnostic: %s", res.Error)
			}
			if failure := res.ProgramFailure; failure.Stage != tools.ProgramFailureStages.CALLVALIDATION || failure.AttemptedCalls != 0 || len(res.Effects) != 0 {
				t.Fatalf("rejection was not preflight: %+v, effects=%v", failure, res.Effects)
			}
			if _, err := os.Stat(filepath.Join(root, "marker")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("no shell should start: %v", err)
			}
		})
	}
}

func TestProgramAllowsBashTimeoutsWithinSharedBudget(t *testing.T) {
	src, _ := shellBatchSource(t, true, program.WithLimits(program.Limits{Timeout: 90 * time.Second}))
	const script = `
rs = call_many([
  {'name':'bash','args':{'command':'pwd','timeout_seconds':90}},
  {'name':'bash','args':{'command':'pwd','timeout_seconds':0}},
  {'name':'bash','args':{'command':'pwd'}}])
emit(all([r['ok'] and r['data'].strip().endswith('[exit 0]') for r in rs]))`
	res, err := src.Execute(t.Context(), tools.ToolCall{ID: "allowed", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
	if err != nil || !res.Success || res.Data.(program.Result).Output != true {
		t.Fatalf("at-limit and default timeouts should dispatch: %v, %v", res, err)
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
