package ui_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type inspectorPlanModel struct {
	turn    int
	pending bool
}

func (*inspectorPlanModel) Name() string { return "inspector-plan-fixture" }

func (m *inspectorPlanModel) Complete(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	calls := []llm.ToolCallFunction{
		{Name: "update_plan", Arguments: `{"plan":[{"step":"review **the fixture**","status":"completed"},{"step":"write the notes","status":"in_progress"}]}`},
		{Name: "save_plan", Arguments: `{"name":"inspector-fixture","content":"# Fixture heading\n\nA **styled** paragraph."}`},
		{Name: "save_plan_append", Arguments: `{"name":"inspector-fixture","content":"\n\n- appended entry"}`},
		{Name: "program", Arguments: `{"script":"emit(call('read', {'path':'.zarlcode/plans/inspector-fixture.md'}))"}`},
		{Name: "update_plan", Arguments: `{"plan":[]}`},
	}
	if m.pending {
		calls[0].Arguments = `{"plan":[{"step":"review **the fixture**","status":"completed"},{"step":"check the results","status":"pending"},{"step":"write the notes","status":"in_progress"}]}`
	}
	turn := m.turn
	m.turn++
	return func(yield func(llm.CompletionChunk, error) bool) {
		if turn < len(calls) {
			yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: calls[turn].Name, Type: "function", Function: calls[turn]}}}, nil)
			return
		}
		yield(llm.CompletionChunk{Content: "done"}, nil)
	}
}

func TestInspectorPlanMarkdown(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, &inspectorPlanModel{pending: true}))
	s.click("skip")
	s.click("home")
	s.click("start-prompt")
	s.v.UI.TextInput("Record the fixture plan")
	s.frames(2)
	s.click("start-new")
	s.wait()
	s.click("inspect-plan")
	text := s.accessible()
	if !strings.Contains(text, "write the notes") || !strings.Contains(text, "check the results") || strings.Contains(text, "review the fixture") {
		t.Fatalf("focus did not show active and remaining steps only: %s", text)
	}
	if strings.Index(text, "write the notes") > strings.Index(text, "check the results") {
		t.Fatalf("focus did not prioritize the active step: %s", text)
	}
	if got := s.text("plan-progress"); got != "1/3 complete · 1 active · 1 remaining" {
		t.Fatalf("plan progress = %q", got)
	}
	s.click("plan-all")
	text = s.accessible()
	if !strings.Contains(text, "review the fixture") || strings.Contains(text, "**the fixture**") || strings.Index(text, "check the results") > strings.Index(text, "write the notes") {
		t.Fatalf("all steps did not preserve order or Markdown: %s", text)
	}
	s.click("plan-markdown")
	text = s.accessible()
	for _, want := range []string{"inspector-fixture.md", "Fixture heading", "styled", "appended entry"} {
		if !strings.Contains(text, want) {
			t.Fatalf("plan Markdown missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "**styled**") || strings.Contains(text, "# Fixture heading") {
		t.Fatalf("plan Markdown exposed as raw markup: %s", text)
	}
	s.click("plan-operations")
	text = s.accessible()
	previous := -1
	for _, want := range []string{"update plan · done", "save plan · done", "extend plan · done", "update plan · failed"} {
		if next := strings.Index(text, want); next <= previous || strings.Count(text, want) != 1 {
			t.Fatalf("plan operation %q missing, duplicated, or out of order: %s", want, text)
		} else {
			previous = next
		}
	}
	if s.text("inspect-plan") != "Plan !" || !strings.Contains(text, "validation: plan array") {
		t.Fatalf("missing plan failure: %s", text)
	}
	body, _ := s.v.UI.Bounds("inspect-body")
	x, y := body.X+16, body.Y+2*22+10 // The successful save operation follows the update.
	s.v.UI.PointerDown(x, y)
	s.v.UI.PointerUp(x, y)
	s.frames(3)
	if !strings.HasPrefix(s.text("inspect-heading"), "save plan  ·  done") {
		t.Fatalf("operation did not open its detail: %s", s.accessible())
	}
	s.click("inspect-input")
	if !strings.Contains(s.accessible(), "inspector-fixture") {
		t.Fatalf("operation input is unavailable: %s", s.accessible())
	}
	s.click("activity-follow")
	// A read of the saved .md is a known Markdown result, unlike raw output.
	s.click("inspect-live")
	text = s.accessible()
	if !strings.Contains(text, "Fixture heading") || strings.Contains(text, "|# Fixture heading") {
		t.Fatalf("Markdown read was not projected: %s", text)
	}
	// A singleton read is a tool, not a batch. Its wrapper is still inspectable.
	if s.v.UI.Visible("activity-calls") || !strings.HasPrefix(s.text("inspect-heading"), "read  ·") {
		t.Fatalf("single read hidden by wrapper: %s", text)
	}
	s.click("activity-parent")
	if !strings.HasPrefix(s.text("inspect-heading"), "tool batch") {
		t.Fatalf("missing wrapper detail: %s", s.accessible())
	}
	s.click("activity-follow")
	s.click("inspect-plan")
	b, _ := s.v.UI.Bounds("conversation")
	clickRead := func() {
		x, y := b.X+20, b.Y+3*24+12
		s.v.UI.PointerDown(x, y)
		s.v.UI.PointerUp(x, y)
		s.frames(3)
	}
	checkRead := func(mark string) {
		t.Helper()
		got := s.accessible()
		if !strings.Contains(got, mark+" read .zarlcode/plans/") || strings.Contains(got, "› read") || strings.Contains(got, "tool batch") || s.text("inspect-heading") != "plan" {
			t.Fatalf("expected one %s read and unchanged plan: %s", mark, got)
		}
	}
	checkRead("◉")
	clickRead()
	checkRead("▾")
	clickRead()
	checkRead("◉")
	s.click("inspect-live")
	s.click("inspect-raw")
	if !strings.Contains(s.accessible(), "|# Fixture heading") {
		t.Fatalf("raw read was not preserved: %s", s.accessible())
	}
	s.click("inspect-plan")
	s.click("plan-markdown")
	s.click("new")
	s.click("inspect-plan")
	text = s.accessible()
	if !strings.Contains(text, "no plan published yet.") || !strings.Contains(text, "Ask the agent for a step-by-step plan") || strings.Contains(text, "Fixture heading") || s.v.UI.Visible("plan-progress") {
		t.Fatalf("new session did not get its own empty plan view: %s", text)
	}
	s.click("sessions")
	s.click("inspect-plan")
	if !strings.Contains(s.accessible(), "Fixture heading") {
		t.Fatalf("returning to a session did not restore its Plan filter: %s", s.accessible())
	}
}
