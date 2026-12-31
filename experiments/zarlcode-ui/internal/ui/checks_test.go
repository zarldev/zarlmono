package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestChecksInspectorUsesRecordedOccurrences(t *testing.T) {
	// Only load a transcript: opening Checks must not run any command or ask
	// the provider to interpret the evidence.
	isolateCommandConfig(t)
	requests := make(chan []llm.Message, 1)
	launch := sessionLaunch(t, sessionModel{inputs: requests})
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.TurnStarted{TurnID: "turn"},
		transcript.ToolStarted{TurnID: "turn", ExecutionID: "first", ToolID: "same", Name: "bash", Input: `{"command":"go test ./..."}`},
		transcript.ToolOutputUpdated{ExecutionID: "first", ToolID: "same", Output: "first attempt\nPASS\n[exit 0]"},
		transcript.ToolFinished{ExecutionID: "first", ToolID: "same"},
		transcript.ToolStarted{TurnID: "turn", ExecutionID: "read", ToolID: "other", Name: "read", Input: `{"path":"notes"}`},
		transcript.ToolOutputUpdated{ExecutionID: "read", ToolID: "other", Output: "go test ./...\nPASS\n[exit 0]"},
		transcript.ToolFinished{ExecutionID: "read", ToolID: "other"},
		transcript.ToolStarted{TurnID: "turn", ExecutionID: "second", ToolID: "same", Name: "bash", Input: `{"command":"go test ./..."}`},
		transcript.ToolOutputUpdated{ExecutionID: "second", ToolID: "same", Output: "second attempt\n" + strings.Repeat("diagnostic\n", 40) + "past the review preview"},
		transcript.ToolFinished{ExecutionID: "second", ToolID: "same"},
		transcript.TurnFinished{TurnID: "turn"},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	record := db.SessionRecord{ID: "checks-fixture", Workspace: launch.Root, Label: "Checks fixture", Model: "fixture", CreatedAt: time.Now()}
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
	s.click("draft")
	s.v.UI.TextInput("/checks")
	s.frames(2)
	s.click("send")
	s.wait()
	if got := s.text("inspect-heading"); got != "Checks · 2" {
		t.Fatalf("checks heading = %q; UI: %s", got, s.accessible())
	}
	if got := s.accessible(); !strings.Contains(got, "↗ Inspect #3") || !strings.Contains(got, "second attempt") || strings.Contains(got, "past the review preview") {
		t.Fatalf("unexpected default selection or preview: %s", got)
	}
	clickNamedRow(t, s, "#1 · exit unknown")
	if got := s.accessible(); !strings.Contains(got, "↗ Inspect #1") || !strings.Contains(got, "first attempt") {
		t.Fatalf("selection didn't open the first occurrence: %s", got)
	}
	clickNamedRow(t, s, "↗ Inspect #1")
	if got := s.accessible(); s.text("inspect-heading") == "Checks · 2" || !strings.Contains(got, "first attempt") || strings.Contains(got, "second attempt") {
		t.Fatalf("link didn't pin the first occurrence: %s", got)
	}
	select {
	case <-requests:
		t.Fatal("opening Checks sent a provider request")
	default:
	}
}
