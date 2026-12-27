package tui_test

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestEfficiencyCountsRepeatedReadRequestsNotDuplicateEvents(t *testing.T) {
	ui := tui.New()
	step(t, ui, teasink.ConversationStartedMsg{TaskID: "root"})
	read := teasink.ToolStartedMsg{TaskID: "root", ToolID: "r1", ToolName: "read", ReadSignature: "same-range"}
	step(t, ui, read)
	step(t, ui, read)
	read.ToolID = "r2"
	step(t, ui, read)
	read.ToolID, read.ReadSignature = "r3", "other-range"
	step(t, ui, read)
	if got := ui.PerformanceDiagnostics().ToolEfficiency.RepeatedReadRequests; got != 1 {
		t.Fatalf("repeat requests=%d, want 1", got)
	}
	step(t, ui, teasink.ConversationEndedMsg{TaskID: "root"})
	step(t, ui, teasink.ConversationStartedMsg{TaskID: "next"})
	read.TaskID = "next"
	step(t, ui, read)
	if got := ui.PerformanceDiagnostics().ToolEfficiency.RepeatedReadRequests; got != 0 {
		t.Fatalf("read signatures survived reset: %d", got)
	}
}

func TestToolEfficiencyAcceptedEvents(t *testing.T) {
	ui := tui.New()
	step(t, ui, teasink.ConversationStartedMsg{TaskID: "root"})
	start := teasink.ToolStartedMsg{TaskID: "root", ToolID: "same", ExecutionID: "p1", ToolName: "program"}
	step(t, ui, start)
	step(t, ui, start)
	child := teasink.ToolStartedMsg{TaskID: "root", ToolID: "read", ExecutionID: "n1", ParentExecutionID: "p1", ToolName: "grep"}
	step(t, ui, child)
	step(t, ui, child)
	done := teasink.ToolCompletedMsg{TaskID: "root", ToolID: "read", ExecutionID: "n1", ParentExecutionID: "p1", ToolName: "grep", Result: code.GrepResult{Truncated: true}}
	step(t, ui, done)
	step(t, ui, done)
	programDone := teasink.ToolCompletedMsg{TaskID: "root", ToolID: "same", ExecutionID: "p1", ToolName: "program", Result: program.Result{Stats: program.Stats{ToolCalls: 3, ParallelBatches: 1}}}
	step(t, ui, programDone)
	step(t, ui, programDone)
	// Reused provider IDs must not collapse distinct executions.
	start.ExecutionID = "p2"
	step(t, ui, start)
	programDone.ExecutionID = "p2"
	programDone.Result = program.Result{Stats: program.Stats{ToolCalls: 1}}
	step(t, ui, programDone)
	step(t, ui, teasink.ToolStartedMsg{TaskID: "root", ToolID: "recover", ToolName: "program_output_read"})
	step(t, ui, teasink.ToolCompletedMsg{TaskID: "root", ToolID: "recover", ToolName: "program_output_read", Result: program.OutputPage{Done: true}})
	step(t, ui, teasink.ToolStartedMsg{TaskID: "root", ToolID: "failed", ToolName: "program"})
	failure := teasink.ToolFailedMsg{TaskID: "root", ToolID: "failed", ToolName: "program", Error: "output truncated"}
	step(t, ui, failure)
	step(t, ui, failure)
	want := tui.ToolEfficiencyDiagnostics{OuterCalls: 4, ProgramCalls: 3, NestedCalls: 1, ProgramStatsReported: 2, ParallelBatches: 1, SingletonPrograms: 1, TruncatedResults: 1, RecoveryReads: 1}
	if got := ui.PerformanceDiagnostics().ToolEfficiency; got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	view := ansi.Strip(strings.Join(ui.RenderCockpitLines(100), "\n"))
	for _, text := range []string{"4 outer · 3 program · 1 nested", "stats 2/3 · batches 1 · singletons 1", "typed truncations 1 · recovery reads 1", "coverage partial"} {
		if !strings.Contains(view, text) {
			t.Errorf("missing %q in %s", text, view)
		}
	}
	step(t, ui, teasink.ConversationEndedMsg{TaskID: "root"})
	step(t, ui, start)
	step(t, ui, programDone)
	if got := ui.PerformanceDiagnostics().ToolEfficiency; got != want {
		t.Fatalf("late events changed counters: %+v", got)
	}
	step(t, ui, teasink.ConversationStartedMsg{TaskID: "next"})
	if got := ui.PerformanceDiagnostics().ToolEfficiency; got != (tui.ToolEfficiencyDiagnostics{}) {
		t.Fatalf("not reset: %+v", got)
	}
}

func TestToolEfficiencyRejectsUncorrelatedEvents(t *testing.T) {
	ui := tui.New()
	step(t, ui, teasink.ConversationStartedMsg{TaskID: "root"})
	for _, e := range []teasink.ToolStartedMsg{
		{TaskID: "stale", ToolID: "old", ToolName: "program"},
		{TaskID: "root", Depth: 1, ToolID: "child", ToolName: "program"},
		{TaskID: "root", ToolID: "orphan", ParentToolID: "missing", ToolName: "grep"},
	} {
		step(t, ui, e)
	}
	step(t, ui, teasink.ToolCompletedMsg{TaskID: "root", ToolID: "missing", ToolName: "program", Result: program.Result{Stats: program.Stats{ToolCalls: 1, ParallelBatches: 1}}})
	if got := ui.PerformanceDiagnostics().ToolEfficiency; got != (tui.ToolEfficiencyDiagnostics{}) {
		t.Fatalf("uncorrelated events counted: %+v", got)
	}
	// Typed payloads, not strings/maps that happen to mention truncation or stats.
	step(t, ui, teasink.ToolStartedMsg{TaskID: "root", ToolID: "p", ToolName: "program"})
	step(t, ui, teasink.ToolCompletedMsg{TaskID: "root", ToolID: "p", ToolName: "program", Result: map[string]any{"stats": program.Stats{ToolCalls: 1}, "Truncated": true}})
	got := ui.PerformanceDiagnostics().ToolEfficiency
	if got.ProgramStatsReported != 0 || got.SingletonPrograms != 0 || got.TruncatedResults != 0 {
		t.Fatalf("guessed stats: %+v", got)
	}
}
