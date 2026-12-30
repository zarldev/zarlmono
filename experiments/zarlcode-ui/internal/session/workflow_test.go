package session_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestLiveSkillsAndMode(t *testing.T) {
	calls := []llm.ToolCallFunction{
		{Name: "skill_load", Arguments: `{"name":"review-source"}`},
		{Name: "skill_load", Arguments: `{"name":"not-a-real-skill"}`},
		{Name: "set_mode", Arguments: `{"mode":"plan","reason":""}`},
		{Name: "set_mode", Arguments: `{"mode":"plan","reason":"collect evidence first"}`},
	}
	n := 0
	launch := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			if n >= len(calls) {
				yield(llm.CompletionChunk{Content: "Ready for the review."}, nil)
				return
			}
			call := calls[n]
			n++
			yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: []string{"skill", "missing", "mode-failure", "mode"}[n-1], Type: "function", Function: call}}}, nil)
		}
	})
	dir := filepath.Join(launch.Root, ".zarlcode", "skills", "review-source")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: review-source\ndescription: Check a test fixture\n---\nReview the provided evidence.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyProgrammaticTools, "off"); err != nil {
		t.Fatal(err)
	}
	var thread session.Thread
	t.Cleanup(thread.Close)
	if !thread.Send(t.Context(), launch, "review the test fixture") {
		t.Fatal("not admitted")
	}
	settle(t, &thread)
	if thread.CallCount() != 4 {
		t.Fatalf("calls=%d, status=%s", thread.CallCount(), thread.Status())
	}
	if thread.Tool(1).Failure != "" || thread.Tool(2).Failure == "" {
		t.Fatalf("incorrect load result: first %q; second %q", thread.Tool(1).Failure, thread.Tool(2).Failure)
	}
	if a, ok := thread.ResultRun(thread.Len() - 1); !ok || a.Skills != "review-source" {
		t.Fatalf("wrong live skills: %q, run found=%t", a.Skills, ok)
	}
	failed, applied := thread.Tool(3), thread.Tool(4)
	if !failed.IsControl() || !applied.IsControl() || failed.Failure == "" || applied.Failure != "" {
		t.Fatalf("wrong mode call outcomes: failed=%+v, applied=%+v", failed, applied)
	}
	var failures int
	for i := 0; i < thread.Len(); i++ {
		who, text := thread.Message(i)
		if who == "tool" && text == "set_mode" || who == "mode" {
			t.Fatalf("routine mode feedback leaked into history: %s: %s", who, text)
		}
		if who == "control failure" && thread.CallAt(i) == 3 {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("mode failure rows = %d, want 1", failures)
	}
	if plan, known := thread.Workflow(); !known || !plan {
		t.Fatalf("applied mode: plan=%t, confirmed=%t", plan, known)
	}
	if reason, byOperator, ok := thread.WorkflowFeedback(); !ok || byOperator || reason != "collect evidence first" {
		t.Fatalf("harness feedback: reason=%q, operator=%t, present=%t", reason, byOperator, ok)
	}
	before := thread.Len()
	thread.ToggleWorkflow()
	if plan, known := thread.Workflow(); !known || plan || thread.Len() != before {
		t.Fatalf("operator change: plan=%t, confirmed=%t, history %d -> %d", plan, known, before, thread.Len())
	}
	if reason, byOperator, ok := thread.WorkflowFeedback(); !ok || !byOperator || reason != "" {
		t.Fatalf("operator feedback: reason=%q, operator=%t, present=%t", reason, byOperator, ok)
	}
}

func TestWorkflowRestoresRecordedModeWithoutApplyingIt(t *testing.T) {
	launch := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		return func(func(llm.CompletionChunk, error) bool) {}
	})
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	launch.Store = settings.Store
	const turn = "recorded-turn"
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.UserSubmitted{Text: "Review the workspace"},
		transcript.TurnStarted{TurnID: turn},
		transcript.ControlRecorded{TurnID: turn, Control: runner.ReplayControl{
			ID: "build-observation", Version: 1, PolicyLabel: "build", SystemDigest: strings.Repeat("a", 64), SurfaceDigest: strings.Repeat("a", 64),
		}},
		transcript.ControlRecorded{TurnID: turn, Control: runner.ReplayControl{
			ID: "plan-observation", Version: 1, PolicyLabel: "plan", SystemDigest: strings.Repeat("b", 64), SurfaceDigest: strings.Repeat("b", 64),
		}},
		transcript.TurnFinished{TurnID: turn},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatalf("record %T: %v", event, err)
		}
	}
	record := db.SessionRecord{ID: "recorded-mode", Workspace: launch.Root, Label: "Recorded mode", Model: "fixture", CreatedAt: time.Now()}
	update, err := engine.TranscriptUpdate(record, 0, reducer.Thread())
	if err != nil {
		t.Fatal(err)
	}
	if err := launch.Store.CommitCompletedTurn(t.Context(), record, update); err != nil {
		t.Fatal(err)
	}
	thread, _, err := session.Resume(t.Context(), launch, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(thread.Close)
	if plan, known := thread.Workflow(); plan || !known {
		t.Fatalf("current mode: plan=%t, confirmed=%t; want Build", plan, known)
	}
	if _, _, ok := thread.WorkflowFeedback(); ok {
		t.Fatal("recorded mode appeared as live feedback")
	}
	var recorded int
	for i := range thread.Len() {
		if who, text := thread.Message(i); who == "mode" && text == "Recorded mode · build → plan" {
			recorded++
		}
	}
	if recorded != 1 {
		t.Fatalf("recorded mode rows = %d, want 1", recorded)
	}
}
