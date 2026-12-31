package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

const (
	recoveryFilename = "fixture.txt"
	recoveryRead     = `call("read", {"path":"fixture.txt"})`
)

// Repeat from the workspace root with:
// go test -count=1 -v ./zarlcode/engine -run '^TestSyntheticRecovery'
func TestSyntheticRecovery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Run("failed_program", func(t *testing.T) {
		root := t.TempDir()
		path := filepath.Join(root, recoveryFilename)
		writeRecoveryFixture(t, path, "fixture data\n")
		r := runRecoveryFixture(t, root, []recoveryStep{
			{script: func(string) string { return `emit("\d")` }},
			{script: func(string) string {
				return recoveryRead + "\n" + `call("read", {"path":"absent.txt"})` + "\n" + `emit(1 // 0)`
			}, usage: &llm.Usage{PromptTokens: 11, CompletionTokens: 2}},
			{script: func(string) string { return `emit(` + recoveryRead + `["data"])` }, usage: &llm.Usage{}},
			{script: func(previous string) string {
				if recoveryAnchor(previous, 1) == "" || !strings.Contains(previous, "fixture data") {
					t.Error("retry did not deliver the intended fixture result")
				}
				return ""
			}},
		})
		r.Correct = checkRecoveryFixture(t, path, "fixture data\n") && !t.Failed()
		logRecoveryReport(t, r)
		if len(r.ProgramFailures) != 2 {
			t.Fatalf("program failures = %d, want 2", len(r.ProgramFailures))
		}
		assertRecoveryFailure(t, r.ProgramFailures[0], tools.ProgramFailureStages.PARSE, 0, 0, 0)
		assertRecoveryFailure(t, r.ProgramFailures[1], tools.ProgramFailureStages.SCRIPTEVALUATION, 2, 2, 1)
		if r.RepeatedReadRequests != 1 || r.RepeatedSuccessfulReads != 1 || r.UsageReported != 2 || r.ReportedInput == nil || *r.ReportedInput != 11 || r.ReportedOutput == nil || *r.ReportedOutput != 2 {
			t.Error("repeat or reported-usage counts do not match the scripted requests")
		}
	})

	// Replay the same edit and initial file change with either evidence source.
	// The third case forces another stale rejection before the bounded reread.
	for _, tc := range []struct {
		name      string
		route     string
		wantStale int
		usage     *llm.Usage
	}{
		{name: "direct", route: "excerpt", wantStale: 1},
		{name: "reread", route: "read", wantStale: 1, usage: &llm.Usage{}},
		{name: "rejected_again", route: "read", wantStale: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, recoveryFilename)
			const before = "header\nold\nfooter\n"
			const changed = "header\nrévised\nfooter\n"
			writeRecoveryFixture(t, path, before)
			var oldAnchor string
			steps := []recoveryStep{
				{script: func(string) string { return `emit(` + recoveryRead + `["data"])` }},
				{tool: "edit", script: func(previous string) string {
					oldAnchor = recoveryAnchor(previous, 2)
					writeRecoveryFixture(t, path, changed)
					return recoveryEdit(t, oldAnchor)
				}},
			}
			if tc.wantStale == 2 {
				steps = append(steps, recoveryStep{tool: "edit", script: func(previous string) string {
					assertRecoveryStale(t, path, changed, previous, oldAnchor)
					return recoveryEdit(t, oldAnchor)
				}})
			}
			if tc.route == "read" {
				steps = append(steps, recoveryStep{script: func(previous string) string {
					assertRecoveryStale(t, path, changed, previous, oldAnchor)
					return `emit(call("read", {"path":"fixture.txt", "offset":1, "limit":1})["data"])`
				}})
			}
			steps = append(steps,
				recoveryStep{tool: "edit", script: func(previous string) string {
					if tc.route == "excerpt" {
						assertRecoveryStale(t, path, changed, previous, oldAnchor)
					}
					return recoveryEdit(t, recoveryAnchor(previous, 2))
				}},
				recoveryStep{script: func(previous string) string {
					if recoveryAnchor(previous, 2) == "" || !strings.Contains(previous, "|final") {
						t.Error("retry did not deliver a successful edit result")
					}
					return ""
				}, usage: tc.usage},
			)
			r := runRecoveryFixture(t, root, steps)
			r.Correct = checkRecoveryFixture(t, path, "header\nfinal\nfooter\n") && !t.Failed()
			logRecoveryReport(t, r)
			if r.StaleRejections != tc.wantStale || r.RepeatedRejections != tc.wantStale-1 || len(r.ExcerptBytes) != tc.wantStale {
				t.Error("stale rejection counters do not match fixture")
			}
			for _, size := range r.ExcerptBytes {
				const wantExcerptBytes = len(changed) - 1 + 3*len("1:HASH|")
				if size == nil || *size != wantExcerptBytes {
					t.Errorf("stale excerpt byte count does not match the three rendered rows (%d bytes)", wantExcerptBytes)
				}
			}
			if (tc.route == "excerpt" && (r.DirectRecoveries != 1 || r.RereadRecoveries != 0)) ||
				(tc.route == "read" && (r.DirectRecoveries != 0 || r.RereadRecoveries != 1)) {
				t.Error("stale recovery classified under the wrong evidence source")
			}
			switch {
			case tc.usage == nil:
				if r.UsageReported != 0 || r.ReportedInput != nil || r.ReportedOutput != nil {
					t.Error("unreported usage was treated as measured")
				}
			case r.UsageReported != 1 || r.ReportedInput == nil || *r.ReportedInput != 0 || r.ReportedOutput == nil || *r.ReportedOutput != 0:
				t.Error("reported zero usage was lost")
			}
		})
	}
}

type recoveryStep struct {
	tool   string // empty selects Code Mode; edit is direct-only
	script func(previous string) string
	usage  *llm.Usage
}

func runRecoveryFixture(t *testing.T, root string, steps []recoveryStep) recoveryReport {
	t.Helper()
	const session = "synthetic-recovery"
	sink := newRecoverySink(t, recoveryScope{root, session})
	attempt := 0
	var task recoveryTask
	var previousID string
	provider := modeProvider(func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
		if attempt == 0 {
			task = recoveryTask{sink.scope, taskscope.IDFrom(ctx)}
		}
		if attempt >= len(steps) || task.id != taskscope.IDFrom(ctx) {
			t.Error("unexpected scripted request or task identity")
			return modeCalls()
		}
		step := steps[attempt]
		attempt++
		script := step.script(modeResult(req.Messages, previousID))
		chunk := llm.CompletionChunk{}
		if step.usage != nil {
			chunk.Usage, chunk.UsageReported = *step.usage, true
		}
		if script == "" {
			chunk.Content, chunk.FinishReason = "done", llm.FinishReasons.STOP
		} else {
			tool, args := step.tool, script
			if tool == "" {
				encoded, err := json.Marshal(map[string]string{"script": script})
				if err != nil {
					t.Fatal(err)
				}
				tool, args = "program", string(encoded)
			}
			previousID = fmt.Sprintf("step-%d", attempt)
			chunk.ToolCalls = []llm.ToolCall{namedModeCall(previousID, tool, args)}
		}
		return func(yield func(llm.CompletionChunk, error) bool) { yield(chunk, nil) }
	})
	live := modeLive(t, root, provider, engine.WithLiveSink(sink))
	live.SetPlanMode(false)
	if err := live.RunTurn(engine.WithToolOutputSession(t.Context(), session), "Run the synthetic recovery fixture."); err != nil {
		t.Fatal(err)
	}
	r := sink.report(task)
	if r.Requests != len(steps) || attempt != len(steps) || !r.Completed || r.WallNS == nil || *r.WallNS < 0 || r.OuterToolNS < 0 || r.NestedToolNS < 0 {
		t.Error("incomplete task, request accounting or timing")
	}
	return r
}

func recoveryEdit(t *testing.T, anchor string) string {
	t.Helper()
	if anchor == "" {
		t.Error("the supplied recovery evidence did not contain the intended anchor")
	}
	return fmt.Sprintf(`{"path":"fixture.txt", "edits":[{"start_line":2,"start_hash":%q,"new_string":"final"}]}`, anchor)
}

func assertRecoveryStale(t *testing.T, path, want, diagnostic, oldAnchor string) {
	t.Helper()
	checkRecoveryFixture(t, path, want)
	if fresh := recoveryAnchor(diagnostic, 2); fresh == "" || fresh == oldAnchor {
		t.Error("stale rejection did not surface a new anchor")
	}
}

func writeRecoveryFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkRecoveryFixture(t *testing.T, path, want string) bool {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("fixture bytes differ from expected state")
		return false
	}
	return true
}

func assertRecoveryFailure(t *testing.T, f recoveryProgramFailure, stage tools.ProgramFailureStage, attempted, returned, succeeded int) {
	t.Helper()
	if f.Stage != stage.String() || f.Attempted == nil || *f.Attempted != attempted ||
		f.Returned == nil || *f.Returned != returned || f.Succeeded == nil || *f.Succeeded != succeeded {
		t.Errorf("failure metrics differ from fixture expectations for stage %s", stage)
	}
}

func logRecoveryReport(t *testing.T, r recoveryReport) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("MF-07 %s", data)
}

// Replay payloads lack ProgramFailure. Even when identifiers collide in other
// scopes, don't join their successful children, requests or task timing.
func TestSyntheticRecoveryIsolation(t *testing.T) {
	local := recoveryTask{recoveryScope{"work-a", "session-a"}, "task-a"}
	for _, tc := range []struct {
		name string
		peer recoveryTask
	}{
		{name: "workspace", peer: recoveryTask{recoveryScope{"work-b", "session-a"}, "task-a"}},
		{name: "session", peer: recoveryTask{recoveryScope{"work-a", "session-b"}, "task-a"}},
		{name: "task", peer: recoveryTask{recoveryScope{"work-a", "session-a"}, "task-b"}},
		{name: "execution", peer: local},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newRecoverySink(t, local.recoveryScope)
			ctx := t.Context()
			s.OnToolStarted(ctx, runner.ToolStarted{TaskID: local.id, ExecutionID: "program", ToolID: "same", ToolName: "program"})
			s.OnToolFailed(ctx, runner.ToolFailed{TaskID: local.id, ExecutionID: "program", ToolID: "same", ToolName: "program"})
			s.scope = tc.peer.recoveryScope // switch fixture event sources serially
			parent := "program"
			if tc.peer == local {
				parent = "other-program"
			} else {
				s.OnProviderAttemptSettled(ctx, runner.ProviderAttemptSettled{TaskID: tc.peer.id, Attempt: 1, Usage: &llm.Usage{PromptTokens: 99}})
				s.OnConversationEnded(ctx, runner.ConversationEnded{TaskID: tc.peer.id, Reason: runner.TerminalCompleted})
			}
			s.OnToolStarted(ctx, runner.ToolStarted{TaskID: tc.peer.id, ExecutionID: "nested", ToolID: "same", ToolName: "read", ParentExecutionID: parent})
			s.OnToolCompleted(ctx, runner.ToolCompleted{TaskID: tc.peer.id, ExecutionID: "nested", ToolID: "same", ParentExecutionID: parent})
			r := s.report(local)
			if r.Requests != 0 || r.WallNS != nil || r.Completed || len(r.ProgramFailures) != 1 || r.ProgramFailures[0] != (recoveryProgramFailure{Stage: "unknown"}) {
				t.Fatal("cross-scope correlation or missing-data classification is incorrect")
			}
			s.scope = local.recoveryScope
			s.OnConversationEnded(ctx, runner.ConversationEnded{TaskID: local.id, Reason: runner.TerminalCompleted})
			r = s.report(local)
			if r.WallNS == nil || *r.WallNS != 0 || r.ProgramFailures[0].Succeeded == nil || *r.ProgramFailures[0].Succeeded != 0 {
				t.Error("a drained task inherited another execution's successful child or lost measured zero")
			}
		})
	}
}
