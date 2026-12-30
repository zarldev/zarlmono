package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestSkillSlashAlias(t *testing.T) {
	isolateCommandConfig(t)
	model := sessionModel{inputs: make(chan []llm.Message, 2)}
	launch := sessionLaunch(t, model)
	for _, name := range []string{"review-source", "changes"} {
		dir := filepath.Join(launch.Root, ".zarlcode", "skills", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		content := "---\nname: " + name + "\ndescription: Review a fixture\n---\nPrivate skill instructions\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("skip")
	s.click("draft")
	u.TextInput("/review-s")
	s.frames(2)
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "/review-source") || strings.Contains(got, "Private skill instructions") {
		t.Fatal("missing skill alias or leaked body", got)
	}
	pressCommandKey(t, s, f.KeyTab, f.Modifiers{})
	if got := s.text("draft"); got != "/review-source" {
		t.Fatalf("Tab completed %q", got)
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	prefix := s.text("draft")
	if !strings.Contains(prefix, `skill named "review-source" with skill_load`) || len(model.inputs) != 0 || u.Focused() != "draft" {
		t.Fatal("bare skill should prepare a task, not send it", prefix, u.Focused())
	}
	pressCommandKey(t, s, f.KeyA, f.Modifiers{Control: true})
	u.TextInput("/review-source inspect this diff")
	s.frames(2)
	s.click("send")
	s.wait()
	if len(model.inputs) != 1 {
		t.Fatal("skill task did not send exactly once")
	}
	messages := <-model.inputs
	if got := messages[len(messages)-1].Content; !strings.Contains(got, prefix+"inspect this diff") || strings.Contains(got, "Private skill instructions") {
		t.Fatal("unexpected skill task", got)
	}
	s.click("draft")
	u.TextInput("/changes")
	s.frames(3)
	if rows := slashSuggestionRows(t, u); len(rows) != 1 || strings.Contains(rows[0].Name, "Review a fixture") {
		t.Fatalf("skill shadowed a built-in: %+v", rows)
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if s.text("inspect-heading") != "changes" {
		t.Fatal("built-in /changes did not open")
	}
	s.click("draft")
	u.TextInput("/help")
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
	if err := u.SetCommandQuery("actions", "review-source"); err != nil {
		t.Fatal(err)
	}
	s.frames(3)
	clickNamedRow(t, s, "/review-source")
	if got := s.text("draft"); got != prefix {
		t.Fatalf("skill in slash menu prepared %q, want %q", got, prefix)
	}
}

func TestSkillNameCompletionAndPreview(t *testing.T) {
	isolateCommandConfig(t)
	launch := sessionLaunch(t, runFixture{})
	dir := filepath.Join(launch.Root, ".zarlcode", "skills", "check-source")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: check-source\ndescription: Inspect **source files**\n---\n## Review checklist\n\nReview all evidence first.\n\n- Run `go test`\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("/skill")
	s.frames(2)
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if s.text("draft") != "/skill " {
		t.Fatalf("missing argument prompt: %q", s.text("draft"))
	}
	s.v.UI.TextInput("check-s")
	s.frames(2)
	if got := s.text("draft"); got != "/skill check-s" {
		t.Fatalf("partial name draft: %q focus: %s", got, s.v.UI.Focused())
	}
	deadline := time.Now().Add(4 * time.Second)
	for !s.v.UI.Visible("slash-suggestions") && time.Now().Before(deadline) {
		s.frames(1)
	}
	if got := s.accessible(); !strings.Contains(got, "/skill check-source") || strings.Contains(got, "Review all evidence first.") {
		t.Fatal("preview before selection or missing suggestion", got)
	}
	pressCommandKey(t, s, f.KeyTab, f.Modifiers{})
	if got := s.text("draft"); got != "/skill check-source" || s.v.UI.Visible("palette") {
		t.Fatalf("Tab did not complete the named skill: %q", got)
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "Review all evidence first.") || s.text("draft") != "" || s.text("state") != "ready" {
		t.Fatal("local preview did not open", got)
	}
	rendered := s.accessible()
	for _, want := range []string{"Inspect source files", "Review checklist", "Run go test"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("missing rendered Catalog text %q: %s", want, rendered)
		}
	}
	if strings.Contains(rendered, "**source files**") || strings.Contains(rendered, "## Review checklist") || strings.Contains(rendered, "`go test`") {
		t.Fatal("Catalog displayed raw Markdown", rendered)
	}
	s.click("catalog-insert")
	if got := s.text("draft"); !strings.Contains(got, `skill named "check-source" with skill_load`) || strings.Contains(got, "Review all evidence first.") {
		t.Fatalf("unexpected draft %q", got)
	}
}

func TestProfileConfigurationIsNotRunEvidence(t *testing.T) {
	isolateCommandConfig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	launch := sessionLaunch(t, runFixture{})
	dir := filepath.Join(launch.Root, ".zarlcode", "agents")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const profile = `---
name: reviewer
description: Review the **current** diff
provider: offline-provider
model: review-model
mode: verify
max_iterations: 8
thinking: true
tool_output_format: json
workspace: /private-workspace
---
Private profile instructions`
	if err := os.WriteFile(filepath.Join(dir, "reviewer.md"), []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "writer.md"), []byte("---\nname: writer\ndescription: Writes documentation\n---\nPrivate instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("/profiles")
	s.frames(2)
	s.click("send")
	s.wait()
	got := strings.Join(strings.Fields(s.accessible()), " ")
	for _, want := range []string{"Agent profiles", "Provider: offline-provider", "Model: review-model", "Mode: verify", "Max iterations: 8", "Thinking: requested", "Tool output: json", "Tool access: set by the harness", "Workspace override not enforced"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "/private-workspace") || strings.Contains(got, "Private profile instructions") {
		t.Fatal("private fields exposed", got)
	}
	clickNamedRow(t, s, "profile  ·  writer")
	if detail := s.accessible(); !strings.Contains(detail, "Provider: Inherited") || !strings.Contains(detail, "Model: Inherited") || !strings.Contains(detail, "Max iterations: Inherited") || strings.Contains(detail, "review-model") {
		t.Fatal("profile inherited fields from a different definition", detail)
	}
	clickNamedRow(t, s, "profile  ·  reviewer")
	s.click("catalog-insert")
	if got := s.text("draft"); !strings.Contains(got, `agent named "reviewer"`) || strings.Contains(got, "offline-provider") {
		t.Fatalf("expected a name-only draft: %q", got)
	}
	s.click("inspect-agents")
	if got := s.accessible(); !strings.Contains(got, "No live agent") || strings.Contains(got, "review-model") {
		t.Fatal("profile shown as run", got)
	}
}

func TestComposerActivityWhileRunning(t *testing.T) {
	provider := heldSuggestionTurn{release: make(chan struct{})}
	launch := sessionLaunch(t, provider)
	launch.Store = nil
	s := openScreen(t, launch)
	s.click("draft")
	s.v.UI.TextInput("begin")
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
	if !s.v.UI.Visible("agent-spinner") || !s.v.UI.Visible("working-time") || s.text("working-time") == "" || s.text("state") != "waiting for provider" {
		t.Fatal("missing active state", s.accessible())
	}
	s.click("new")
	if s.v.UI.Visible("agent-spinner") || s.v.UI.Visible("return-to-run") {
		t.Fatal("wrong session status", s.accessible())
	}
	clickNamedRow(t, s, "begin, running")
	if !s.v.UI.Visible("working-details") {
		t.Fatal("did not return to active session", s.accessible())
	}
	close(provider.release)
	s.wait()
	if s.v.UI.Visible("agent-spinner") || s.v.UI.Visible("working-time") || s.text("state") != "ready" {
		t.Fatal("stale progress", s.accessible())
	}
}

func TestComposerPlanCount(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, &inspectorPlanModel{}))
	s.click("start-prompt")
	s.v.UI.TextInput("plan")
	s.frames(2)
	s.click("start-new")
	s.wait()
	if s.text("step-count") != "Plan 1/2" {
		t.Fatal("missing plan counts", s.accessible())
	}
	s.click("step-count")
	if s.text("inspect-heading") != "plan" {
		t.Fatal("plan control did not navigate")
	}
}
