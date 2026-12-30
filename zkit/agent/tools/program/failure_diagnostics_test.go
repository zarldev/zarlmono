package program_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestProgramOutputDiagnosticsExactBoundary(t *testing.T) {
	// The prefix is 8 UTF-8 bytes but 16 serialized bytes: emoji (4), newline
	// (2), quote (2), backslash (2) and HTML-escaped '<' (6).
	const prefix = "🙂\n\"\\<"
	const limit = 65_536
	for _, tc := range []struct {
		name    string
		size    int
		retain  bool
		closed  bool
		kind    tools.Kind
		receipt bool
	}{
		{name: "exact without retention", size: limit},
		{name: "exact with retention", size: limit, retain: true},
		{name: "overflow without retention", size: limit + 1, kind: tools.Kinds.VALIDATION},
		{name: "overflow with receipt", size: limit + 1, retain: true, kind: tools.Kinds.BUDGET, receipt: true},
		{name: "overflow with unavailable retainer", size: limit + 1, retain: true, closed: true, kind: tools.Kinds.BUDGET},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := prefix + strings.Repeat("x", tc.size-18) // two outer quotes
			var executions atomic.Int32
			inner := diagnosticFixture(&executions, func(call tools.ToolCall) (*tools.ToolResult, error) {
				return tools.Success(call.ID, payload), nil
			})
			store := program.NewOutputStore()
			t.Cleanup(store.Close)
			if tc.closed {
				store.Close()
			}
			source, err := program.NewSource(inner, program.WithPolicy(func(tools.ToolSpec) bool { return true }))
			if err != nil {
				t.Fatal(err)
			}
			if tc.retain {
				program.WithOutputRetainer(store)(source)
			}
			result, err := source.Execute(t.Context(), tools.ToolCall{
				ID: "outer", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": `emit(call("read")["data"])`},
			})
			if err != nil || result == nil {
				t.Fatalf("execute: %v", err)
			}
			if tc.size == limit {
				if !result.Success || result.Data.(program.Result).String() != payload || result.ProgramFailure != (tools.ProgramFailure{}) {
					t.Fatalf("exact boundary did not succeed unmodified: %s", result.Error)
				}
			} else {
				assertOutputErrorKind(t, result.Err, tc.kind)
				want := tools.ProgramFailure{Stage: tools.ProgramFailureStages.EMIT, AttemptedCalls: 1, ReturnedCalls: 1, SerializedBytes: tc.size, LimitBytes: limit, ReceiptIssued: tc.receipt}
				if result.Success || result.ProgramFailure != want || strings.Contains(result.Error, "receipt=") != tc.receipt {
					t.Fatalf("overflow = %+v (%s), want %+v", result.ProgramFailure, result.Error, want)
				}
				wire, err := json.Marshal(result)
				if err != nil || strings.Contains(string(wire), "serialized_bytes") || strings.Contains(string(wire), "ProgramFailure") {
					t.Fatalf("observer diagnosis entered the result envelope: %s (%v)", wire, err)
				}
				if tc.receipt {
					if !strings.Contains(result.Error, "Do not rerun the program") {
						t.Fatal("recovery no longer advises against replay")
					}
					id := outputReceipt(t, result.Error)
					page, err := store.Read(t.Context(), program.OutputReadArgs{Receipt: id})
					if err != nil || page.TotalBytes != tc.size || !strings.HasPrefix(page.Content, `"🙂\n\"\\\u003c`) {
						t.Fatalf("retained JSON has wrong byte size or encoding (size=%d): %v", page.TotalBytes, err)
					}
				}
			}
			if executions.Load() != 1 {
				t.Fatalf("inner executions = %d, want 1", executions.Load())
			}
		})
	}
}

func TestProgramFailureDiagnosticsThroughRunner(t *testing.T) {
	const limit = 65_536
	const nestedLimit = 90_000
	const readSize = 50_097 // serialized string, including quotes
	const batch = `call_many([{"name":"read"}, {"name":"read"}])`
	for _, tc := range []struct {
		name, script string
		data         any
		innerError   error
		outer, child tools.ProgramFailure
		executions   int32
		completed    int
		retain       bool
	}{
		{name: "malformed", script: `emit(call("read", {"bad":"\d"}))`, outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.PARSE}},
		{name: "bad call arguments", script: `emit(call("read", 1))`, outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.CALLVALIDATION}},
		{name: "rejected before dispatch", script: `emit(call("missing"))`, outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.CALLVALIDATION}, child: tools.ProgramFailure{Stage: tools.ProgramFailureStages.CALLVALIDATION}},
		{name: "two successful children overflow on emit", script: `emit([r["data"] for r in ` + batch + `])`, data: strings.Repeat("x", readSize-2),
			outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.EMIT, AttemptedCalls: 2, ReturnedCalls: 2, SerializedBytes: 2*readSize + 3, LimitBytes: limit}, executions: 2, completed: 2},
		{name: "overflow with receipt", script: `emit("x" * 65535)`, retain: true,
			outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.EMIT, SerializedBytes: limit + 1, LimitBytes: limit, ReceiptIssued: true}},
		{name: "handled dispatch failure", script: `r=call("read"); emit(r["error"] if not r["ok"] else "unexpected")`, innerError: errors.New("synthetic failure"),
			child: tools.ProgramFailure{Stage: tools.ProgramFailureStages.DISPATCH, AttemptedCalls: 1}, executions: 1, completed: 1},
		{name: "unchecked failure followed by evaluation error", script: `emit(len(call("read")["data"]))`, innerError: errors.New("synthetic failure"),
			outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.SCRIPTEVALUATION, AttemptedCalls: 1}, child: tools.ProgramFailure{Stage: tools.ProgramFailureStages.DISPATCH, AttemptedCalls: 1}, executions: 1},
		{name: "text indexed as dictionary", script: `emit(call("read")["data"]["body"])`, data: "plain text",
			outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.SCRIPTEVALUATION, AttemptedCalls: 1, ReturnedCalls: 1}, executions: 1, completed: 1},
		{name: "conversion limit handled", script: `emit(call("read"))`, data: strings.Repeat("z", nestedLimit-1),
			child: tools.ProgramFailure{Stage: tools.ProgramFailureStages.NESTEDRESULTCONVERSION, AttemptedCalls: 1, ReturnedCalls: 1, SerializedBytes: nestedLimit + 1, LimitBytes: nestedLimit}, executions: 1, completed: 1},
		{name: "conversion before serialization", script: `emit(call("read")["ok"])`, data: make(chan int),
			child: tools.ProgramFailure{Stage: tools.ProgramFailureStages.NESTEDRESULTCONVERSION, AttemptedCalls: 1, ReturnedCalls: 1, LimitBytes: nestedLimit}, executions: 1, completed: 1},
		{name: "emit before serialization", script: `emit("small"); emit({1: "invalid"})`, outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.EMIT, LimitBytes: limit}},
		{name: "missing emit", script: `x=1`, outer: tools.ProgramFailure{Stage: tools.ProgramFailureStages.EMIT, LimitBytes: limit}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var executions atomic.Int32
			inner := diagnosticFixture(&executions, func(call tools.ToolCall) (*tools.ToolResult, error) {
				if tc.innerError != nil {
					return nil, tc.innerError
				}
				return tools.Success(call.ID, tc.data), nil
			})
			source, err := program.NewSource(inner, program.WithPolicy(func(tools.ToolSpec) bool { return true }), program.WithLimits(program.Limits{MaxToolResultBytes: nestedLimit}))
			if err != nil {
				t.Fatal(err)
			}
			if tc.retain {
				store := program.NewOutputStore()
				t.Cleanup(store.Close)
				program.WithOutputRetainer(store)(source)
			}
			args, err := json.Marshal(program.Args{Script: tc.script})
			if err != nil {
				t.Fatal(err)
			}
			client := runnertest.NewClient([][]llm.CompletionChunk{
				{runnertest.ChunkToolCall("outer", "program", string(args))}, {runnertest.ChunkText("done")},
			})
			sink := &programDiagnosticSink{}
			result := runner.New(client, runner.WithTools(source), runner.WithSink(sink)).Run(t.Context(), runner.TaskSpec{Prompt: "fixture", MaxIterations: 2})
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			for _, message := range result.Messages {
				if message.Role == "tool" && (strings.Contains(message.Content, "serialized_bytes") || strings.Contains(message.Content, "ProgramFailure")) {
					t.Fatal("diagnosis entered model-visible tool history")
				}
			}
			if executions.Load() != tc.executions || sink.completed != tc.completed {
				t.Fatalf("executions/completed = %d/%d, want %d/%d", executions.Load(), sink.completed, tc.executions, tc.completed)
			}
			remaining := map[string]tools.ProgramFailure{}
			if tc.outer.Stage.IsValid() {
				remaining[""] = tc.outer
			}
			if tc.child.Stage.IsValid() {
				remaining["outer"] = tc.child
			}
			for _, event := range sink.failures {
				want, ok := remaining[event.ParentToolID]
				if !ok || event.ProgramFailure != want {
					t.Fatalf("unexpected failure for parent %q: %+v, want %+v", event.ParentToolID, event.ProgramFailure, want)
				}
				if event.ParentToolID == "" && want.ReceiptIssued && (event.Kind != tools.Kinds.BUDGET || !strings.Contains(event.Error, "Do not rerun the program")) {
					t.Fatalf("recovery semantics changed: %s (%s)", event.Error, event.Kind)
				}
				delete(remaining, event.ParentToolID)
			}
			if len(remaining) != 0 {
				t.Fatalf("missing failure events: %+v", remaining)
			}
		})
	}
}

func diagnosticFixture(calls *atomic.Int32, execute func(tools.ToolCall) (*tools.ToolResult, error)) *fakeSource {
	return &fakeSource{tools: map[tools.ToolName]fakeTool{
		"read": {spec: tools.ToolSpec{Name: "read"}, fn: func(_ context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
			calls.Add(1)
			return execute(call)
		}},
	}}
}

type programDiagnosticSink struct {
	runner.NopSink
	mu        sync.Mutex
	completed int
	failures  []runner.ToolFailed
}

func (s *programDiagnosticSink) OnToolCompleted(_ context.Context, _ runner.ToolCompleted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.completed++
}

func (s *programDiagnosticSink) OnToolFailed(_ context.Context, event runner.ToolFailed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = append(s.failures, event)
}
