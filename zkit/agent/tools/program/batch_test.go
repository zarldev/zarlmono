package program_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestStructuredBatchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	inner := &fakeSource{tools: map[tools.ToolName]fakeTool{
		"cancel": {spec: tools.ToolSpec{Name: "cancel"}, fn: func(_ context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
			cancel()
			return tools.Success(call.ID, "late"), nil
		}},
	}}
	src, err := program.NewSource(inner, program.WithPolicy(func(tools.ToolSpec) bool { return true }))
	if err != nil {
		t.Fatal(err)
	}
	result, err := src.Execute(ctx, tools.ToolCall{ID: "batch", ToolName: program.ToolName, Arguments: tools.ToolParameters{"calls": []program.BatchCall{{Name: "cancel"}}}})
	if err != nil || result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.TRANSIENT || result.ProgramFailure.Stage != tools.ProgramFailureStages.DISPATCH || result.ProgramFailure.AttemptedCalls != 1 {
		t.Fatalf("cancelled batch: %+v, %v", result, err)
	}
}

func TestStructuredBatchOverflow(t *testing.T) {
	src, _ := shellBatchSource(t, false, program.WithLimits(program.Limits{MaxOutputBytes: 16}))
	result, err := src.Execute(t.Context(), tools.ToolCall{ID: "batch", ToolName: program.ToolName, Arguments: tools.ToolParameters{"calls": []program.BatchCall{{Name: "ls"}}}})
	if err != nil || result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.BUDGET || result.ProgramFailure.Stage != tools.ProgramFailureStages.EMIT || len(result.AdmissionReferences) != 0 {
		t.Fatalf("overflow: %+v, %v", result, err)
	}
}
func TestStructuredCalls(t *testing.T) {
	const literal = `can't parse as a script: [for x in data], \.go$`
	inner := &fakeSource{tools: map[tools.ToolName]fakeTool{
		"echo": {spec: tools.ToolSpec{Name: "echo"}, fn: func(_ context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
			result := tools.Success(call.ID, call.Arguments["value"])
			result.AdmissionReferences = []tools.AdmissionReference{{Namespace: "completion", ID: "echo"}}
			result.DisplayAnnotations = []string{"advice"}
			return result, nil
		}},
		"missing": {spec: tools.ToolSpec{Name: "missing"}, fn: func(_ context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
			return tools.Failure(call.ID, tools.NotFound("missing", "not found")), nil
		}},
	}}
	src, err := program.NewSource(inner, program.WithPolicy(func(tools.ToolSpec) bool { return true }))
	if err != nil {
		t.Fatal(err)
	}
	res, err := src.Execute(t.Context(), tools.ToolCall{ID: "batch", ToolName: program.ToolName, Arguments: tools.ToolParameters{"calls": []any{
		map[string]any{"name": "missing"}, map[string]any{"name": "echo", "args": map[string]any{"value": literal}},
	}}})
	if err != nil || !res.Success {
		t.Fatalf("batch: %+v, %v", res, err)
	}
	got := res.Data.(program.Result)
	if got.Stats.ExecutionSteps != 0 || got.Stats.ToolCalls != 2 || got.Stats.ParallelBatches != 1 {
		t.Fatalf("unexpected stats: %+v", got.Stats)
	}
	rows := got.Output.([]any)
	first, second := rows[0].(map[string]any), rows[1].(map[string]any)
	if first["ok"] != false || first["error"] == "" || second["ok"] != true || second["data"] != literal {
		t.Fatalf("results: %#v", rows)
	}
	if len(res.AdmissionReferences) != 1 || res.AdmissionReferences[0].ID != "echo" || !slices.Equal(res.DisplayAnnotations, []string{"advice"}) {
		t.Fatalf("lost evidence: %+v", res)
	}
}

func TestStructuredBatchPolicy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shell bool
	}{{name: "no shell"}, {name: "foreground shell", shell: true}} {
		t.Run(tc.name, func(t *testing.T) {
			src, _ := shellBatchSource(t, tc.shell)
			var names []any
			for tool := range src.Tools(t.Context()) {
				if spec := tool.Definition(); spec.Name == program.ToolName {
					if len(spec.Parameters.Required) != 0 {
						t.Fatalf("required: %v", spec.Parameters.Required)
					}
					names = spec.Parameters.Properties["calls"].Items.Properties["name"].Enum
				}
			}
			if !slices.Contains(names, any("read")) || slices.Contains(names, any("bash")) != tc.shell || slices.Contains(names, any("edit")) {
				t.Fatalf("batch capabilities: %v", names)
			}
			calls := []program.BatchCall{{Name: "bash", Args: tools.ToolParameters{"command": "printf marker > sample"}}, {Name: "read", Args: tools.ToolParameters{"path": "sample"}}}
			result, err := src.Execute(t.Context(), tools.ToolCall{ID: "batch", ToolName: program.ToolName, Arguments: tools.ToolParameters{"calls": calls}})
			if err != nil {
				t.Fatal(err)
			}
			if !tc.shell {
				if result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.PERMISSION || result.ProgramFailure.AttemptedCalls != 0 {
					t.Fatalf("denied batch: %+v", result)
				}
				return
			}
			if !result.Success || len(result.Effects) == 0 {
				t.Fatalf("ordered batch: %+v", result)
			}
			data := result.Data.(program.Result).Output.([]any)[1].(map[string]any)
			if data["ok"] != true || !strings.Contains(data["data"].(string), "marker") {
				t.Fatalf("read did not follow shell: %+v", data)
			}
		})
	}
}

func TestStructuredBatchValidation(t *testing.T) {
	read := program.BatchCall{Name: "read", Args: tools.ToolParameters{"path": "sample"}}
	for _, tc := range []struct {
		name   string
		params tools.ToolParameters
		want   tools.Kind
	}{
		{"empty", tools.ToolParameters{"calls": []any{}}, tools.Kinds.VALIDATION},
		{"both", tools.ToolParameters{"calls": []program.BatchCall{read}, "script": "emit(1)"}, tools.Kinds.VALIDATION},
		{"no name", tools.ToolParameters{"calls": []program.BatchCall{read, {}}}, tools.Kinds.VALIDATION},
		{"bad args", tools.ToolParameters{"calls": []any{map[string]any{"name": "read", "args": "bad"}}}, tools.Kinds.VALIDATION},
		{"edit last", tools.ToolParameters{"calls": []program.BatchCall{read, {Name: "edit"}}}, tools.Kinds.PERMISSION},
		{"count", tools.ToolParameters{"calls": []program.BatchCall{read, read, read}}, tools.Kinds.BUDGET},
		{"bytes", tools.ToolParameters{"calls": []program.BatchCall{{Name: "read", Args: tools.ToolParameters{"path": strings.Repeat("a", 150)}}}}, tools.Kinds.BUDGET},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, _ := shellBatchSource(t, false, program.WithLimits(program.Limits{MaxToolCalls: 2, MaxParallelCalls: 2, MaxScriptBytes: 128}))
			res, err := src.Execute(t.Context(), tools.ToolCall{ID: "batch", ToolName: program.ToolName, Arguments: tc.params})
			if err != nil || res.Success || res.Err == nil || res.Err.Kind != tc.want || res.ProgramFailure.AttemptedCalls != 0 || len(res.Effects) != 0 {
				t.Fatalf("wanted %v before dispatch, got %+v, %v", tc.want, res, err)
			}
		})
	}
}
