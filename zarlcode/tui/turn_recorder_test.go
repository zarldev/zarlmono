package tui_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestTurnRecorderMatchesAppliedTimeline(t *testing.T) {
	ctx := t.Context()
	f := newBeforeFixture(t)
	plain := engine.NewTurnRecorder(f.ui.CanonicalThread(), transcript.UserSubmitted{Text: "work"})
	step := func(label string, emit func(runner.EventSink)) {
		t.Helper()
		emit(plain)
		emit(f.sink)
		f.applyEvents()
		thread, intent, err := plain.Snapshot()
		if err != nil || intent != transcript.Persistences.PERSISTENCEIMMEDIATE {
			t.Fatalf("%s: persistence %v, error %v", label, intent, err)
		}
		got, err := thread.RecordsSince(0)
		if err != nil {
			t.Fatal(err)
		}
		ui := f.ui.CanonicalThread()
		want, err := ui.RecordsSince(0)
		if err != nil {
			t.Fatal(err)
		}
		if thread.Revision() != ui.Revision() || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: plain rev=%d entries=%d, UI rev=%d entries=%d", label, thread.Revision(), len(got), ui.Revision(), len(want))
		}
	}
	step("start", func(s runner.EventSink) {
		s.OnConversationStarted(ctx, runner.ConversationStarted{TaskID: "root", Prompt: "work"})
	})
	step("reasoning", func(s runner.EventSink) {
		s.OnThinking(ctx, runner.Thinking{TaskID: "root", Delta: "considering"})
	})
	for index, text := range []string{"first", "second"} {
		step(text, func(s runner.EventSink) {
			s.OnContent(ctx, runner.Content{TaskID: "root", Delta: text, ContentOutputIndex: &index})
		})
	}
	for _, execution := range []string{"one", "two"} {
		step("start "+execution, func(s runner.EventSink) {
			s.OnToolStarted(ctx, runner.ToolStarted{TaskID: "root", ToolID: "reused", ExecutionID: execution, ToolName: "read", Parameters: map[string]any{"path": "test.go", "api_key": "hidden"}})
		})
		step("output "+execution, func(s runner.EventSink) {
			s.OnToolOutput(ctx, runner.ToolOutputProgress{TaskID: "root", ToolID: "reused", ExecutionID: execution, ToolName: "read", Text: "preview"})
		})
		step("result "+execution, func(s runner.EventSink) {
			s.OnToolCompleted(ctx, runner.ToolCompleted{TaskID: "root", ToolID: "reused", ExecutionID: execution, ToolName: "read", Duration: time.Second,
				Effects: []tools.Effect{{Kind: tools.EffectFile, File: &tools.FileEffect{Op: tools.FileRead, Path: "test.go"}}}})
		})
	}
	step("spawn", func(s runner.EventSink) {
		s.OnToolStarted(ctx, runner.ToolStarted{TaskID: "root", ToolID: "spawn", ExecutionID: "launch", ToolName: "agent_spawn", Parameters: map[string]any{"agent": "reader", "prompt": "check"}})
	})
	step("child", func(s runner.EventSink) {
		s.OnConversationStarted(ctx, runner.ConversationStarted{TaskID: "child", Depth: 1, ParentExecutionID: "launch", ParentToolCallID: "spawn", AgentName: "reader", Prompt: "check"})
	})
	step("spawn settled", func(s runner.EventSink) {
		s.OnToolCompleted(ctx, runner.ToolCompleted{TaskID: "root", ToolID: "spawn", ExecutionID: "launch", ToolName: "agent_spawn"})
	})
	step("root cancelled", func(s runner.EventSink) {
		s.OnConversationEnded(ctx, runner.ConversationEnded{TaskID: "root", Reason: runner.TerminalCancelled})
	})
	step("stale terminal", func(s runner.EventSink) {
		s.OnConversationEnded(ctx, runner.ConversationEnded{TaskID: "root", Reason: runner.TerminalCompleted})
	})
	step("late child", func(s runner.EventSink) {
		s.OnContent(ctx, runner.Content{TaskID: "child", Depth: 1, Delta: "late result"})
	})
	step("child settled", func(s runner.EventSink) {
		s.OnConversationEnded(ctx, runner.ConversationEnded{TaskID: "child", Depth: 1, Reason: runner.TerminalCompleted})
	})
	if _, err := f.ui.CanonicalThread().CaptureCheckpoint(); err != nil {
		t.Fatal(err)
	}
}
