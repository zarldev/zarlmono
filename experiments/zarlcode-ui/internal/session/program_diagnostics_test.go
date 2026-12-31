package session_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestLiveProgramDiagnosis(t *testing.T) {
	for _, tc := range []struct {
		name, script, stage, counts string
	}{
		{name: "malformed", script: `emit(`, stage: "parse", counts: "0; results returned (including failures): 0"},
		{name: "after read", script: `emit(call('read',{'path':'sample.txt'})['data']['body'])`, stage: "script evaluation", counts: "1; results returned (including failures): 1"},
		{name: "mixed outcomes", script: `a=call('read',{'path':'sample.txt'}); b=call('read',{'path':'absent.txt'}); emit(1//0)`, stage: "script evaluation", counts: "2; results returned (including failures): 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, err := json.Marshal(map[string]string{"script": tc.script})
			if err != nil {
				t.Fatal(err)
			}
			requests := 0
			launch := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
				requests++
				return func(yield func(llm.CompletionChunk, error) bool) {
					if requests == 1 {
						yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "batch", Type: "function", Function: llm.ToolCallFunction{Name: "program", Arguments: string(args)}}}}, nil)
						return
					}
					yield(llm.CompletionChunk{Content: "finished"}, nil)
				}
			})
			if err := os.WriteFile(filepath.Join(launch.Root, "sample.txt"), []byte("private child value"), 0o600); err != nil {
				t.Fatal(err)
			}
			var th session.Thread
			t.Cleanup(th.Close)
			if !th.Send(t.Context(), launch, "Run one diagnostic") {
				t.Fatal("turn not admitted")
			}
			settle(t, &th)
			if th.CallCount() == 0 || requests != 2 {
				t.Fatalf("calls %d, requests %d", th.CallCount(), requests)
			}
			outer := th.Tool(1)
			if outer.Name != "program" || outer.Failure == "" || !outer.Done {
				t.Fatalf("missing outer failure: %+v", outer)
			}
			if _, current := any(runner.ToolFailed{}).(interface{ ProgramFailureSummary() string }); !current {
				if outer.ProgramDiagnostic != "" {
					t.Fatal("standalone runner has no stage metadata")
				}
				return
			}
			got := outer.ProgramDiagnostic
			if !strings.Contains(got, tc.stage) || !strings.Contains(got, "Calls attempted: "+tc.counts) || strings.Contains(got, "private child value") || strings.Contains(got, "succeeded") {
				t.Fatalf("unexpected live diagnosis: %q", got)
			}
		})
	}
}

func TestRecordedProgramFailureHasNoInventedMeasurements(t *testing.T) {
	r := transcript.NewReducer()
	for _, event := range []any{
		transcript.TurnStarted{TurnID: "old"},
		transcript.ToolStarted{TurnID: "old", ExecutionID: "p", ToolID: "p", Name: "program"},
		transcript.ToolFinished{ExecutionID: "p", ToolID: "p", Failed: true, FailureKind: "validation"},
		transcript.TurnFinished{TurnID: "old"},
	} {
		if _, err := r.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	th := resumeDiffFixture(t, r.Thread())
	if got := th.Tool(1); got.ProgramDiagnostic != "" || !strings.Contains(got.Failure, "validation") {
		t.Fatalf("restored failure = %+v", got)
	}
}
