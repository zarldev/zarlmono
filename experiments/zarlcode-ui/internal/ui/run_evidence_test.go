package ui_test

import (
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestInspectorDirectoryScopesRunEvidence(t *testing.T) {
	isolateCommandConfig(t)
	launch := sessionLaunch(t, &revisionModel{})
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.UserSubmitted{Text: "Inspect the workspace"},
		transcript.TurnStarted{TurnID: "root"},
		transcript.ToolStarted{TurnID: "root", ExecutionID: "spawn", ToolID: "spawn", Name: "agent_spawn"},
		transcript.SubagentReserved{SpawnExecutionID: "spawn", SpawnToolID: "spawn", AgentName: "Reviewer", Prompt: "Review the child edits"},
		transcript.SubagentStarted{TurnID: "child", SpawnExecutionID: "spawn", SpawnToolID: "spawn", AgentName: "Reviewer", Provider: "recorded-provider", Model: "recorded-model", Prompt: "Review the child edits"},
		transcript.ToolFinished{ExecutionID: "spawn", ToolID: "spawn"},
		transcript.ToolStarted{TurnID: "root", ExecutionID: "root-check", ToolID: "check", Name: "bash", Input: `{"command":"go test ./root"}`},
		transcript.ToolFinished{ExecutionID: "root-check", ToolID: "check", Failed: true, FailureKind: "root failure"},
		transcript.ToolStarted{TurnID: "child", ExecutionID: "child-write", ToolID: "write", Name: "write", Input: `{"path":"child.txt"}`},
		transcript.DiffAdded{TurnID: "child", Path: "child.txt", Diff: "@@ -0,0 +1 @@\n+child revision"},
		transcript.ToolFinished{ExecutionID: "child-write", ToolID: "write"},
		transcript.ToolStarted{TurnID: "child", ExecutionID: "child-check", ToolID: "check", Name: "bash", Input: `{"command":"go test ./child"}`},
		transcript.ToolOutputUpdated{ExecutionID: "child-check", ToolID: "check", Output: "child diagnostics\n[exit 0]"},
		transcript.ToolFinished{ExecutionID: "child-check", ToolID: "check", Failed: true, FailureKind: "check failure"},
		transcript.AssistantDelta{TurnID: "child", Delta: "Child result summary"},
		transcript.SubagentFinished{TurnID: "child", Status: transcript.SubagentFailed},
		transcript.AssistantDelta{TurnID: "root", Delta: "Root result summary"},
		transcript.TurnFinished{TurnID: "root"},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatalf("record %T: %v", event, err)
		}
	}
	record := db.SessionRecord{ID: "run-evidence", Workspace: launch.Root, Label: "Run evidence", Model: "fixture", CreatedAt: time.Now()}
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
	pressCommandKey(t, s, f.KeyK, f.Modifiers{Control: true})
	s.v.UI.TextInput("View agents")
	s.frames(2)
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if s.v.UI.Focused() != "inspector-items" {
		t.Fatal("agent command did not focus the run list", s.accessible())
	}
	press := func(key f.Key) {
		s.v.UI.KeyDown(key, false)
		s.frames(3)
	}
	press(f.KeyRight) // Parent to direct child.
	if heading := s.text("inspect-heading"); !strings.Contains(heading, "1 failed") {
		t.Fatalf("expected failure count in agent header, got %q", heading)
	}
	s.capture("inspector-agents")
	got := strings.Join(strings.Fields(s.accessible()), " ")
	for _, want := range []string{"Review the child edits", "recorded-provider", "recorded-model", "recorded · failed", "Timing not recorded", "Usage not recorded", "Parent: Turn 1", "Latest call · 2 in this run", "Child result summary"} {
		if !strings.Contains(got, want) {
			t.Fatalf("child detail missing %q: %s", want, got)
		}
	}
	press(f.KeyLeft)
	if got := s.accessible(); !strings.Contains(got, "Child: Reviewer") {
		t.Fatalf("parent lacks child link: %s", got)
	}
	press(f.KeyRight)
	for _, tc := range []struct{ link, heading, evidence, excluded string }{
		{"↗ Checks · 1", "Run checks · 1", "child diagnostics", "go test ./root"},
		{"↗ Failures · 1", "Run failures · 1", "↗ Inspect #4", "↗ Inspect #2"},
		{"↗ Changed files", "Run changed files · 1", "+child revision", "↗ Inspect #2"},
	} {
		if tc.link == "↗ Checks · 1" {
			press(f.KeyEnter)
			if s.v.UI.Focused() != "inspect-body" {
				t.Fatal("Enter did not move into agent evidence")
			}
			for range 32 {
				if node := visibleToolNode(t, s, "inspect-body", tc.link); node.Focused || node.Selected == f.AccessibilityTrue {
					break
				}
				press(f.KeyDown)
			}
			press(f.KeyEnter)
		} else {
			clickNamedRow(t, s, tc.link)
		}
		if got := s.accessible(); s.text("inspect-heading") != tc.heading || !strings.Contains(got, tc.evidence) || strings.Contains(got, tc.excluded) {
			t.Fatalf("%s opened wrong evidence: %s", tc.link, got)
		}
		if tc.link == "↗ Changed files" {
			clickNamedRow(t, s, "↗ View recorded diff")
			if got := s.accessible(); !strings.Contains(s.text("inspect-heading"), "child.txt") || !strings.Contains(got, "+child revision") {
				t.Fatalf("change link did not open the recorded diff: %s", got)
			}
		}
		back := func() { pressCommandKey(t, s, f.KeyB, f.Modifiers{Control: true, Shift: true}) }
		if tc.link == "↗ Checks · 1" {
			press(f.KeyEnter)
			if !strings.Contains(s.text("inspect-heading"), "#4") {
				t.Fatal("check link lost the child occurrence", s.accessible())
			}
		}
		if tc.link != "↗ Failures · 1" {
			back()
			if got := s.text("inspect-heading"); got != tc.heading {
				t.Fatalf("Back from evidence = %q; want %q", got, tc.heading)
			}
		}
		back()
		if got := s.accessible(); !strings.Contains(got, "Review the child edits") || !strings.Contains(got, "recorded-model") {
			t.Fatal("Back did not return to the selected child", got)
		}
	}

	s.click("inspect-agents")
	clickNamedRow(t, s, "↗ Draft follow-up")
	draft := s.text("draft")
	if !strings.Contains(draft, "Do not retry yet") || strings.Contains(draft, "Child result summary") || s.v.UI.Visible("stop") {
		t.Fatalf("expected an unsent follow-up without agent output: %q", draft)
	}
	clickNamedRow(t, s, "↗ Draft follow-up")
	if s.text("draft") != draft {
		t.Fatal("existing draft was modified")
	}
	s.click("agent-review")
	if got := s.text("inspect-heading"); got != "Run activity · 2" {
		t.Fatalf("full run review = %q", got)
	}
}
