package ui_test

import (
	"context"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type meteredModel struct{}

func (meteredModel) Name() string { return "metered" }
func (meteredModel) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		yield(llm.CompletionChunk{Content: "Checked the workspace.", UsageReported: true, Usage: llm.Usage{
			PromptTokens: 1200, CachedTokens: 800, CompletionTokens: 42, TotalTokens: 1242,
		}, Execution: &llm.ExecutionObservation{ReportedCost: llm.ReportedCost{
			Amount: 0.0125, Currency: "EUR", Reported: true, CoverageKnown: true,
		}}}, nil)
	}
}

func TestReopenedUsageDialog(t *testing.T) {
	launch := sessionLaunch(t, meteredModel{})
	t.Run("save", func(t *testing.T) {
		s := openScreen(t, launch)
		s.click("skip")
		s.click("draft")
		s.v.UI.TextInput("Save the provider totals")
		s.frames(2)
		s.click("send")
		s.wait()
	})
	s := openScreen(t, launch)
	s.click("recent")
	s.wait()
	s.click("session-usage")
	if !strings.Contains(s.text("usage-tokens"), "1242 reported") || s.text("usage-cost") != "Provider-reported cost · 0.0125 EUR" {
		t.Fatal("resumed accounting missing", s.accessible())
	}
	if got := s.text("usage-context"); !strings.Contains(got, "not yet available") || s.v.UI.Visible("usage-notice") {
		t.Fatalf("stale runtime details in restored dialog: %q", got)
	}
}

func TestUsageAndRecapAreSessionLocal(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, meteredModel{}))
	s.click("skip")
	u := s.v.UI
	if u.Visible("session-usage") || u.Visible("session-summary") {
		t.Fatal("no evidence in empty tab")
	}
	s.click("draft")
	u.TextInput("Review the workspace")
	s.frames(2)
	s.click("send")
	s.wait()
	if label := s.text("session-usage"); !strings.Contains(label, "1242 tokens") || !strings.Contains(label, "% left") {
		t.Fatalf("usage label %q, want reported total and remaining context", label)
	}
	s.capture("desktop-session-footer")
	s.click("session-usage")
	if text := s.text("usage-tokens"); !strings.Contains(text, "1200 input") || !strings.Contains(text, "42 output") || !strings.Contains(text, "800 cached") {
		t.Fatalf("usage breakdown = %q", text)
	}
	if text := s.text("usage-context"); !strings.Contains(text, "128000") || !strings.Contains(text, "Estimated") || strings.Contains(text, "1242 of") {
		t.Fatalf("context must be the root history estimate, not cumulative usage: %q", text)
	}
	if got := s.text("usage-cost"); got != "Provider-reported cost · 0.0125 EUR" {
		t.Fatalf("provider subtotal = %q", got)
	}
	s.capture("desktop-usage")
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	s.click("session-summary")
	if !strings.Contains(s.text("inspect-heading"), "Session summary") || !strings.Contains(s.accessible(), "No recognized checks") {
		t.Fatal("summary must not interpret the model's reply as test evidence", s.accessible())
	}
	s.capture("desktop-session-summary")
	s.click("new")
	if u.Visible("session-usage") || u.Visible("session-summary") {
		t.Fatal("previous session's signals leaked")
	}
	s.click("draft")
	u.TextInput("/usage")
	s.frames(2)
	s.click("send")
	if s.text("usage-tokens") != "Usage not reported." || strings.Contains(s.text("usage-cost"), "EUR") || !u.Visible("usage-close") {
		t.Fatal("missing usage must not be reported as zero", s.accessible())
	}
	s.click("usage-close")
	pressCommandKey(t, s, f.KeyPeriod, f.Modifiers{Control: true})
	if !strings.Contains(s.text("session-usage"), "1242 tokens") {
		t.Fatal("session switch lost the usage readout")
	}
}
