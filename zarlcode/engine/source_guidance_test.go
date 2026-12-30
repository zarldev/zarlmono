package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	. "github.com/zarldev/zarlmono/zarlcode/engine"

	"github.com/zarldev/zarlmono/zarlcode/instructions"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

type guidanceFakeSource struct {
	result *tools.ToolResult
}

func (s guidanceFakeSource) Tools(context.Context) iter.Seq[tools.Tool] {
	return func(func(tools.Tool) bool) {}
}

func (s guidanceFakeSource) Execute(context.Context, tools.ToolCall) (*tools.ToolResult, error) {
	cloned := *s.result
	return &cloned, nil
}

func TestGuidanceSourceAnnotatesSuccessfulRead(t *testing.T) {
	t.Parallel()
	src := NewGuidanceSource(guidanceFakeSource{result: &tools.ToolResult{
		Success:    true,
		Data:       "1:abcd|package runner\n",
		ExecutedAt: time.Now(),
	}}, []instructions.NestedDoc{
		{RelPath: "zkit/AGENTS.md"},
		{RelPath: "zkit/agent/runner/AGENTS.md"},
	})

	result, err := src.Execute(t.Context(), tools.ToolCall{
		ToolName:  code.ToolNameRead,
		Arguments: tools.ToolParameters{"path": "zkit/agent/runner/run.go"},
	})
	if err != nil {
		t.Fatalf("execute read: %v", err)
	}
	body, ok := result.Data.(string)
	if !ok {
		t.Fatalf("result data type = %T, want string", result.Data)
	}
	for _, want := range []string{
		"Applicable guidance",
		"`zkit/agent/runner/AGENTS.md`",
		"`zkit/AGENTS.md`",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("annotated read missing %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "zkit/agent/runner/AGENTS.md") > strings.Index(body, "zkit/AGENTS.md") {
		t.Fatalf("nearest guidance was not first:\n%s", body)
	}
}

func TestGuidanceSourceLeavesUnguidedAndFailedResultsUnchanged(t *testing.T) {
	t.Parallel()
	docs := []instructions.NestedDoc{{RelPath: "pkg/AGENTS.md"}}
	cases := []struct {
		name   string
		call   tools.ToolCall
		result *tools.ToolResult
	}{
		{
			name:   "unguided read",
			call:   tools.ToolCall{ToolName: code.ToolNameRead, Arguments: tools.ToolParameters{"path": "other/file.go"}},
			result: &tools.ToolResult{Success: true, Data: "body"},
		},
		{
			name:   "failed read",
			call:   tools.ToolCall{ToolName: code.ToolNameRead, Arguments: tools.ToolParameters{"path": "pkg/file.go"}},
			result: &tools.ToolResult{Success: false, Error: "nope"},
		},
		{
			name:   "other tool",
			call:   tools.ToolCall{ToolName: code.ToolNameGrep, Arguments: tools.ToolParameters{"path": "pkg"}},
			result: &tools.ToolResult{Success: true, Data: "body"},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			src := NewGuidanceSource(guidanceFakeSource{result: tt.result}, docs)
			t.Parallel()
			got, err := src.Execute(t.Context(), tt.call)
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if got.Data != tt.result.Data || got.Error != tt.result.Error {
				t.Fatalf("result changed: got %#v want %#v", got, tt.result)
			}
		})
	}
}

func TestGuidanceSourceAnnotatesRetrieveCodePaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const source = "package pkg\nfunc Target() string { return \"a long body that must be truncated\" }\n"
	for path, content := range map[string]string{
		"pkg/nested/target.go": source,
		"pkg/nested/second.go": source,
		"plain/target.go":      source,
		"pkg/AGENTS.md":        "outer private fixture body",
		"pkg/nested/AGENTS.md": "nearest private fixture body",
	} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	docs, errs := instructions.ListNestedContext(t.Context(), root)
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ws.Close(); err != nil {
			t.Error(err)
		}
	})
	reg := tools.NewRegistry(code.NewRetrieveCodeTool(ws))
	guided := NewGuidanceSource(reg, docs)
	src, err := program.NewSource(guided, program.WithManifest(program.NewManifest(t.Context(), reg, program.Features{})))
	if err != nil {
		t.Fatal(err)
	}

	const hint = "Applicable guidance (load before changing files in this subtree): `pkg/nested/AGENTS.md`, `pkg/AGENTS.md`"
	t.Run("direct machine value", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, root, query string
			paths             []string
			annotations       []string
		}{
			{name: "guided hit", root: "pkg", query: "Target", paths: []string{"pkg/nested/second.go"}, annotations: []string{hint}},
			{name: "unguided hit", root: "plain", query: "Target", paths: []string{"plain/target.go"}},
			{name: "miss", root: "pkg", query: "zqxvbn"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				result, err := guided.Execute(t.Context(), tools.ToolCall{ToolName: code.ToolNameRetrieveCode, Arguments: tools.ToolParameters{
					"query": tc.query, "root": tc.root, "output": "json", "max_files": 1, "max_bytes_per_chunk": 20,
				}})
				if err != nil || !result.Success {
					t.Fatalf("retrieve: result=%+v err=%v", result, err)
				}
				data, ok := result.Data.(code.RetrieveCodeResult)
				if !ok {
					t.Fatalf("retrieve data type = %T, want code.RetrieveCodeResult", result.Data)
				}
				if paths := data.Paths(); !slices.Equal(paths, tc.paths) {
					t.Fatalf("Paths() = %v, want %v", paths, tc.paths)
				}
				if len(tc.paths) != 0 && !data.Payload.Chunks[0].Truncated {
					t.Fatal("missing chunk truncation")
				}
				if got := result.DisplayAnnotations; !slices.Equal(got, tc.annotations) {
					t.Errorf("annotations = %q, want %q", got, tc.annotations)
				}
				if data.Payload.Truncated != (tc.root == "pkg") {
					t.Fatalf("scan truncation = %v, root %q", data.Payload.Truncated, tc.root)
				}
			})
		}
		result, err := guided.Execute(t.Context(), tools.ToolCall{ToolName: code.ToolNameRetrieveCode, Arguments: tools.ToolParameters{"query": "", "root": "pkg", "output": "json"}})
		if err != nil || result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.VALIDATION || !strings.Contains(result.Error, "query required") || len(result.DisplayAnnotations) != 0 {
			t.Fatalf("invalid query: result=%+v err=%v", result, err)
		}
	})

	t.Run("direct labeled observation", func(t *testing.T) {
		t.Parallel()
		client := runnertest.NewClient([][]llm.CompletionChunk{
			{runnertest.ChunkToolCall("direct", "retrieve_code", `{"query":"Target","root":"pkg","max_files":1,"max_bytes_per_chunk":20}`)},
			{runnertest.ChunkText("done")},
		})
		sink := &runnertest.Sink{}
		res := runner.New(client, runner.WithTools(guided), runner.WithSink(sink)).Run(t.Context(), runner.TaskSpec{Prompt: "inspect the fixture"})
		if res.Err != nil {
			t.Fatal(res.Err)
		}
		event, ok := sink.FirstToolCompleted()
		if !ok {
			t.Fatal("missing retrieval completion")
		}
		data, ok := event.Result.(code.RetrieveCodeResult)
		if !ok {
			t.Fatalf("event result type = %T, want code.RetrieveCodeResult", event.Result)
		}
		want := data.String() + "\n\n" + hint
		if !strings.HasPrefix(want, "retrieve_code: 1 chunk(s)") || !strings.Contains(want, "pkg/nested/second.go:L") || event.FormattedResult != want {
			t.Fatalf("direct formatted result = %q, want labeled result plus guidance: %q", event.FormattedResult, want)
		}
		if got := guidanceToolMessages(res.Messages); !slices.Equal(got, []string{want}) {
			t.Errorf("direct tool messages = %q, want %q", got, want)
		}
	})
	const single = `r = call("retrieve_code", {"query":"Target", "root":"pkg", "output":"json", "max_files":1, "max_bytes_per_chunk":20})
assertion = r["ok"] and r["data"]["Payload"]["truncated"] and r["data"]["Payload"]["chunks"][0]["truncated"]
emit(r["data"]["Payload"]["chunks"][0]["name"] if assertion else r)`
	const batch = `rs = call_many([
    {"name":"retrieve_code", "args":{"query":"Target", "root":"plain", "output":"json"}},
    {"name":"retrieve_code", "args":{"query":"zqxvbn", "root":"pkg", "output":"json"}},
    {"name":"retrieve_code", "args":{"query":"Target", "root":"pkg", "output":"json", "max_files":1, "max_bytes_per_chunk":20}},
    {"name":"retrieve_code", "args":{"query":"", "root":"pkg", "output":"json"}},
])
if rs[0]["ok"] and rs[0]["data"]["Payload"]["chunks"][0]["path"] == "plain/target.go" and rs[1]["ok"] and not rs[1]["data"]["Payload"]["chunks"] and rs[2]["ok"] and rs[2]["data"]["Payload"]["truncated"] and rs[2]["data"]["Payload"]["chunks"][0]["truncated"] and not rs[3]["ok"] and "query required" in rs[3]["error"]:
    emit(rs[2]["data"]["Payload"]["chunks"][0]["path"])
else:
    emit(rs)`
	for _, tc := range []struct{ name, script, want string }{
		{name: "program.call", script: single, want: "Target"},
		{name: "program.call_many", script: batch, want: "pkg/nested/second.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := src.Execute(t.Context(), tools.ToolCall{ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": tc.script}})
			if err != nil || !result.Success {
				t.Fatalf("program: result=%+v err=%v", result, err)
			}
			if data, ok := result.Data.(program.Result); !ok || data.Output != tc.want {
				t.Fatalf("emitted data = %#v, want %q", result.Data, tc.want)
			}
			if got := result.DisplayAnnotations; !slices.Equal(got, []string{hint}) {
				t.Errorf("program annotations = %q, want %q", got, hint)
			}
		})
	}

	t.Run("model observation", func(t *testing.T) {
		t.Parallel()
		encoded, err := json.Marshal(program.Args{Script: batch})
		if err != nil {
			t.Fatal(err)
		}
		client := runnertest.NewClient([][]llm.CompletionChunk{
			{runnertest.ChunkToolCall("reused", "program", string(encoded))},
			{runnertest.ChunkToolCall("same-turn", "program", `{"script":"emit('same turn')"}`)},
			{runnertest.ChunkText("done")},
			{runnertest.ChunkToolCall("reused", "program", `{"script":"emit('fresh')"}`)},
			{runnertest.ChunkText("done")},
		})
		r := runner.New(client, runner.WithTools(src))
		for _, tc := range []struct {
			task string
			want []string
		}{
			{task: "guided", want: []string{"pkg/nested/second.go\n\n" + hint, "same turn"}},
			{task: "fresh", want: []string{"fresh"}},
		} {
			res := r.Run(t.Context(), runner.TaskSpec{ID: taskscope.ID(tc.task), Prompt: "inspect the fixture"})
			if res.Err != nil {
				t.Fatal(res.Err)
			}
			if got := guidanceToolMessages(res.Messages); !slices.Equal(got, tc.want) {
				t.Errorf("%s tool messages = %q, want %q", tc.task, got, tc.want)
			}
		}
	})
}

func guidanceToolMessages(messages []llm.Message) []string {
	var contents []string
	for _, message := range messages {
		if message.Role == llm.RoleTool {
			contents = append(contents, message.Content)
		}
	}
	return contents
}
