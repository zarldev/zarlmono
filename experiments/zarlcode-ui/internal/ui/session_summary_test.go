package ui_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
)

func openSessionSummary(t *testing.T, s *screen) {
	t.Helper()
	pressCommandKey(t, s, f.KeyK, f.Modifiers{Control: true})
	if err := s.v.UI.SetCommandQuery("actions", "Session summary"); err != nil {
		t.Fatal(err)
	}
	s.frames(2)
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if got := s.text("inspect-heading"); got != "Session summary" || s.v.UI.Visible("inspector-items") {
		t.Fatalf("summary did not open as a Review document: %q\n%s", got, s.accessible())
	}
}

func summaryBody(s *screen) string {
	var text strings.Builder
	for _, node := range s.v.UI.AccessibilityTree() {
		if strings.HasPrefix(node.WidgetID, "inspect-body::a11y:row:") {
			fmt.Fprintln(&text, node.Name)
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}

func summaryContains(t *testing.T, s *screen, wants ...string) {
	t.Helper()
	got := summaryBody(s)
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Fatalf("inspector missing %q: %s", want, got)
		}
	}
}

func TestSessionSummaryRestoredEvidence(t *testing.T) {
	isolateCommandConfig(t)
	requests := make(chan []llm.Message, 1)
	launch := sessionLaunch(t, sessionModel{inputs: requests})
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.UserSubmitted{Text: "Review the workspace"},
		transcript.TurnStarted{TurnID: "root"},
		transcript.ToolStarted{TurnID: "root", ExecutionID: "launch", ToolID: "spawn", Name: "agent_spawn"},
		transcript.SubagentReserved{SpawnExecutionID: "launch", SpawnToolID: "spawn", AgentName: "Reviewer"},
		transcript.SubagentStarted{TurnID: "child", SpawnExecutionID: "launch", SpawnToolID: "spawn", AgentName: "Reviewer", Provider: "saved-provider", Model: "saved-model"},
		transcript.ToolFinished{ExecutionID: "launch", ToolID: "spawn"},
		transcript.ToolStarted{TurnID: "root", ExecutionID: "root-edit", ToolID: "same", Name: "write", Input: `{"path":"review.txt"}`},
		transcript.DiffAdded{TurnID: "root", Path: "review.txt", Diff: "+first-revision"},
		transcript.ToolFinished{ExecutionID: "root-edit", ToolID: "same"},
		transcript.ToolStarted{TurnID: "child", ExecutionID: "child-edit", ToolID: "same", Name: "edit", Input: `{"path":"review.txt"}`},
		transcript.DiffAdded{TurnID: "child", Path: "review.txt", Diff: "-first-revision\n+second-revision"},
		transcript.ToolFinished{ExecutionID: "child-edit", ToolID: "same"},
		transcript.DiffAdded{TurnID: "root", Path: "review.txt", Diff: "-second-revision\n+unlinked-revision"},
		transcript.ToolStarted{TurnID: "root", ExecutionID: "restored-check", ToolID: "check", Name: "bash", Input: `{"command":"go test ./..."}`},
		transcript.ToolOutputUpdated{ExecutionID: "restored-check", ToolID: "check", Output: "CHECK_OUTPUT_SENTINEL\nPASS\n[exit 0]"},
		transcript.ToolFinished{ExecutionID: "restored-check", ToolID: "check"},
		transcript.ToolStarted{TurnID: "child", ExecutionID: "failed-read", ToolID: "read", Name: "read", Input: `{"path":"missing.txt"}`},
		transcript.ToolFinished{ExecutionID: "failed-read", ToolID: "read", Failed: true, FailureKind: "read error"},
		transcript.PlanUpdated{TurnID: "root", Plan: code.Plan{Steps: []code.PlanStep{
			{Text: "Record evidence", Status: code.StepStatuses.COMPLETED},
			{Text: "Review the pending work", Status: code.StepStatuses.INPROGRESS},
		}}},
		transcript.SubagentFinished{TurnID: "child", Status: transcript.SubagentCompleted},
		transcript.TurnFinished{TurnID: "root"},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatalf("record %T: %v", event, err)
		}
	}
	record := db.SessionRecord{ID: "summary-fixture", Workspace: launch.Root, Label: "Summary fixture", Model: "not-evidence-for-any-edit", CreatedAt: time.Now()}
	update, err := engine.TranscriptUpdate(record, 0, reducer.Thread())
	if err != nil {
		t.Fatal(err)
	}
	if err := launch.Store.CommitCompletedTurn(t.Context(), record, update); err != nil {
		t.Fatal(err)
	}

	s := openScreen(t, launch)
	s.click("recent")
	s.wait()
	openSessionSummary(t, s)
	s.capture("desktop-recorded-summary")
	summaryContains(t, s, "Unverified · no check with exit 0 recorded.")
	summaryContains(t, s, "restored history", "5 calls · 2 runs · 1 changed path", "Failed calls · 1",
		"Recognized checks · 1", "Exit 0: 0 · Nonzero exit: 0", "Missing exit evidence: 1",
		"Plan · 1/2 complete", "1 remaining · 1 in progress", "review.txt · 3 revisions",
		"Reviewer · saved-provider / saved-model", "Provider not recorded", "Agent not recorded")
	if got := summaryBody(s); strings.Contains(got, "CHECK_OUTPUT_SENTINEL") || strings.Contains(got, record.Model) {
		t.Fatalf("summary included output or inferred attribution: %s", got)
	}
	for _, evidence := range []struct{ link, heading, body string }{
		{"↗ Failed calls", "Failures · 1", "↗ Inspect #5"},
		{"↗ Recognized checks", "Checks · 1", "CHECK_OUTPUT_SENTINEL"},
		{"↗ Plan", "plan", "Review the pending work"},
		{"↗ Diff 1/3 · #2", "recorded  ·  review.txt", "+first-revision"},
		{"↗ Diff 2/3 · #3", "recorded  ·  review.txt", "+second-revision"},
		{"↗ Diff 3/3", "recorded  ·  review.txt", "+unlinked-revision"},
	} {
		clickNamedRow(t, s, evidence.link)
		if got := s.text("inspect-heading"); got != evidence.heading {
			t.Fatalf("%q led to %q, want %q", evidence.link, got, evidence.heading)
		}
		summaryContains(t, s, evidence.body)
		s.click("inspector-back")
		if got := s.text("inspect-heading"); got != "Session summary" {
			t.Fatalf("Back from %q led to %q", evidence.link, got)
		}
	}
	select {
	case <-requests:
		t.Fatal("reviewing evidence sent a provider request")
	default:
	}
}

// Emit one call per request so occurrence order is deterministic. The test's
// executable supplies real exit codes and one gated foreground operation.
type summaryCheckModel struct{ step int }

func (*summaryCheckModel) Name() string { return "summary-check-fixture" }

func (m *summaryCheckModel) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	m.step++
	step := m.step
	return func(yield func(llm.CompletionChunk, error) bool) {
		args := [...]string{
			`{"command":"PATH=./checkbin:/usr/bin:/bin go test good"}`,
			`{"command":"PATH=./checkbin:/usr/bin:/bin go test bad"}`,
			`{"command":"PATH=./checkbin:/usr/bin:/bin go test slow", "timeout_seconds":1}`,
			`{"command":"PATH=./checkbin:/usr/bin:/bin go test job", "background":true}`,
			`{"command":"PATH=./checkbin:/usr/bin:/bin go test gated", "timeout_seconds":15}`,
		}
		if step == len(args)+1 {
			yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "live-write", Type: "function",
				Function: llm.ToolCallFunction{Name: "write", Arguments: `{"path":"live-note.txt","content":"live-revision"}`}}}}, nil)
			return
		}
		if step > len(args) {
			yield(llm.CompletionChunk{Content: "Fixture turn complete"}, nil)
			return
		}
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: fmt.Sprintf("check-%d", step), Type: "function",
			Function: llm.ToolCallFunction{Name: "bash", Arguments: args[step-1]}}}}, nil)
	}
}

func TestSessionSummaryLiveAndEmptyEvidence(t *testing.T) {
	isolateCommandConfig(t)
	launch := sessionLaunch(t, &summaryCheckModel{})
	bin := filepath.Join(launch.Root, "checkbin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	const checkScript = `#!/bin/sh
case "$2" in
    good) exit 0 ;;
    bad) echo 'PASS [exit 0]'; exit 7 ;;
    slow) exec sleep 30 ;;
    job) while [ ! -f release ]; do sleep .05; done; exit 4 ;;
    gated) while [ ! -f release ]; do sleep .05; done; exit 0 ;;
esac
exit 99
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(checkScript), 0700); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("skip")
	openSessionSummary(t, s)
	summaryContains(t, s, "Session: ready", "No recorded failed calls", "No recognized checks recorded", "No file changes recorded")
	s.click("draft")
	s.v.UI.TextInput("Run the fixture checks")
	s.frames(2)
	s.click("send")
	waitForFrame(t, s, func() bool {
		return strings.Contains(summaryBody(s), "Recognized checks · 5")
	})
	summaryContains(t, s, "Session: running", "Exit 0: 1 · Nonzero exit: 1", "Running: 1 · Timed out: 1",
		"Missing exit evidence: 1", "Jobs · 1 running · 0 failed")
	s.click("draft")
	s.v.UI.TextInput("Queue a follow-up")
	s.frames(2)
	s.click("send")
	waitForFrame(t, s, func() bool { return strings.Contains(summaryBody(s), "1 queued follow-up") })
	s.click("queue-remove")
	waitForFrame(t, s, func() bool { return !strings.Contains(summaryBody(s), "1 queued follow-up") })
	if err := os.WriteFile(filepath.Join(launch.Root, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	waitForFrame(t, s, func() bool {
		body := summaryBody(s)
		return strings.Contains(body, "Session: ready") && strings.Contains(body, "Jobs · 0 running · 1 failed")
	})
	summaryContains(t, s, "Exit 0: 2 · Nonzero exit: 1", "Running: 0 · Timed out: 1", "Missing exit evidence: 1")
	clickNamedRow(t, s, "↗ Jobs")
	if got := s.text("inspect-heading"); !strings.Contains(got, "exit 4") {
		t.Fatalf("Jobs opened unexpected evidence: %q\n%s", got, s.accessible())
	}
	s.click("inspector-back")
	summaryContains(t, s, "Jobs · 0 running · 1 failed", "live-note.txt · 1 revision", "Agent · Provider not recorded / Model not recorded")
	clickNamedRow(t, s, "↗ Diff 1/1 · #6")
	summaryContains(t, s, "+live-revision")
	s.click("inspector-back")
	summaryContains(t, s, "live-note.txt · 1 revision")
}
