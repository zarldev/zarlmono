package ui_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type runFixture struct{}

func (runFixture) Name() string { return "run-fixture" }
func (runFixture) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		yield(llm.CompletionChunk{Content: "The run is complete.", UsageReported: true, Usage: llm.Usage{PromptTokens: 17, CompletionTokens: 5, TotalTokens: 22}}, nil)
	}
}

const workflowReason = "Collect evidence first and compare the two approaches before editing the workspace."

type workflowFixture struct {
	runFixture
	reason    string
	requested bool
}

func (m *workflowFixture) Complete(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
	if m.requested {
		return m.runFixture.Complete(ctx, req)
	}
	m.requested = true
	return func(yield func(llm.CompletionChunk, error) bool) {
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "set-plan", Type: "function", Function: llm.ToolCallFunction{
			Name: "set_mode", Arguments: `{"mode":"plan","reason":"` + m.reason + `"}`,
		}}}}, nil)
	}
}

func TestWorkflowFailureShowsReasonAndOpensCall(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, &workflowFixture{reason: ""}))
	s.click("start-prompt")
	s.v.UI.TextInput("Review the two approaches")
	s.frames(2)
	s.click("start-new")
	s.wait()

	if got := s.text("workflow-mode"); got != "Build" {
		t.Fatalf("mode after rejected change = %q, want Build", got)
	}
	got := strings.Join(strings.Fields(s.accessible()), " ")
	if !strings.Contains(got, "reason must contain") || strings.Contains(got, "set mode · inspect") {
		t.Fatalf("expected the rejection reason in the conversation: %s", got)
	}
	clickNamedRow(t, s, "↗ set mode failed")
	s.click("inspect-input")
	if got := s.accessible(); !strings.Contains(got, "plan") {
		t.Fatalf("missing requested mode in failed call input: %s", got)
	}
}

func TestWorkflowHarnessChangeAndRestore(t *testing.T) {
	launch := sessionLaunch(t, &workflowFixture{reason: workflowReason})
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyProgrammaticTools, "off"); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("Review the two approaches")
	s.frames(2)
	s.click("start-new")
	s.wait()
	if got := s.text("workflow-mode"); got != "Plan" {
		t.Fatalf("live mode = %q, want Plan: %s", got, s.accessible())
	}
	checkModeStatus(t, s, "Changed by agent", workflowReason)
	if strings.Contains(s.accessible(), "Plan mode ·") {
		t.Fatal("applied mode leaked into the conversation")
	}

	resumed := openScreen(t, launch)
	resumed.click("recent")
	resumed.wait()
	if got := resumed.text("workflow-mode"); got != "Build" {
		t.Fatalf("restored mode = %q, want current Build policy", got)
	}
	if resumed.v.UI.Visible("workflow-status") {
		t.Fatal("resumed session inherited live harness feedback", resumed.accessible())
	}
}
func TestWorkflowFooterAndEvidence(t *testing.T) {
	launch := sessionLaunch(t, runFixture{})
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("A first turn")
	s.frames(2)
	s.click("start-new")
	s.wait()
	footer, _ := s.v.UI.Bounds("session-footer")
	for _, id := range []string{"workflow-mode", "turn-duration", "active-model"} {
		b, ok := s.v.UI.Bounds(id)
		if !ok || b.W < 1 || b.Y < footer.Y || b.Y+b.H > footer.Y+footer.H+1 || s.text(id) == "" {
			t.Fatalf("%s=%v, footer=%v", id, b, footer)
		}
	}
	checkRunSpacing := func(view *screen) {
		t.Helper()
		tree := view.v.UI.AccessibilityTree()
		for i, node := range tree {
			if !strings.HasPrefix(node.Name, "↗ Run details") {
				continue
			}
			if node.SetSize != node.PositionInSet+1 || i+1 >= len(tree) || tree[i+1].Parent != node.Parent || tree[i+1].Name != "" {
				t.Fatal("expected exactly one blank row after Run details", view.accessible())
			}
			return
		}
		t.Fatal("missing Run details")
	}
	checkRunSpacing(s)
	clickNamedRow(t, s, "↗ Run details")
	if got := strings.Join(strings.Fields(s.accessible()), " "); !strings.Contains(got, "22 tokens") || !strings.Contains(got, "17 in / 5 out") || !strings.Contains(got, "Result preview") {
		t.Fatalf("missing live evidence: %s", got)
	}
	original := s.text("workflow-mode")
	s.click("workflow-mode")
	changed := s.text("workflow-mode")
	if changed == original {
		t.Fatal("operator mode not confirmed", s.accessible())
	}
	checkModeStatus(t, s, "Changed by you", "You switched this session to "+changed+" mode.")
	s.click("workflow-mode")
	if s.text("workflow-mode") != original {
		t.Fatalf("mode not restored: %s", s.accessible())
	}
	s.click("expand-inspector")
	if !strings.Contains(s.accessible(), "Restore inspector size") {
		t.Fatal("missing restore action")
	}
	s.click("expand-inspector")
	s.click("hide-inspector")
	s.wait()
	if s.v.UI.Visible("inspector") {
		t.Fatal("inspector still visible")
	}
	resumed := openScreen(t, launch)
	resumed.click("recent")
	resumed.wait()
	checkRunSpacing(resumed)
	clickNamedRow(t, resumed, "↗ Run details · recorded")
	// The footer now restores the whole session rollup. The individual
	// recorded run must still not inherit those tokens or a live duration.
	if got := resumed.text("session-usage"); got != "22 tokens" {
		t.Fatalf("restored session usage = %q", got)
	}
	if got := summaryBody(resumed); !strings.Contains(got, "Timing not recorded") || !strings.Contains(got, "Usage not recorded") || strings.Contains(got, "22 tokens") || !strings.Contains(got, "Result preview") {
		t.Fatal("incorrect restored evidence", got)
	}
	if resumed.v.UI.Visible("workflow-status") {
		t.Fatal("resumed session inherited live operator feedback")
	}
}

func checkModeStatus(t *testing.T, s *screen, name, reason string) {
	t.Helper()
	mode, _ := s.v.UI.Bounds("workflow-mode")
	status, ok := s.v.UI.Bounds("workflow-status")
	if !ok || status.W <= 0 || status.X < mode.X+mode.W || s.text("workflow-status") != name {
		t.Fatalf("status %q at %v, mode at %v", s.text("workflow-status"), status, mode)
	}
	if widget, ok := s.v.UI.Lookup("workflow-status"); !ok || widget.Tooltip != reason {
		t.Fatal("missing full reason in tooltip")
	}
	var exact int
	for _, node := range s.v.UI.AccessibilityTree() {
		if node.WidgetID == "workflow-status" && node.Name == name && node.Description == reason {
			exact++
		} else if strings.Contains(strings.ToLower(node.Name), strings.ToLower(name)) || strings.Contains(node.Name, reason) {
			t.Fatalf("duplicate mode feedback in %q", node.Name)
		}
	}
	if exact != 1 {
		t.Fatalf("expected one accessible footer status, got %d", exact)
	}
}
