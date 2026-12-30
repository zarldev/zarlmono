package ui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type blockModel struct{ step int }

func (*blockModel) Name() string { return "message-blocks" }
func (m *blockModel) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	m.step++
	return func(yield func(llm.CompletionChunk, error) bool) {
		if m.step != 1 && m.step != 3 {
			yield(llm.CompletionChunk{Content: "finished"}, nil)
			return
		}
		args := `{"script":"a=call('read',{'path':'alpha.txt'})\nb=call('ls',{'path':'.'})\nc=call('read',{'path':'missing.txt'})\nemit('parent evidence')"}`
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "wrapper", Type: "function", Function: llm.ToolCallFunction{Name: "program", Arguments: args}}}}, nil)
	}
}

func TestMessageActivityViews(t *testing.T) {
	launch := sessionLaunch(t, &blockModel{})
	if err := os.WriteFile(filepath.Join(launch.Root, "alpha.txt"), []byte("first evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("review files")
	s.frames(2)
	s.click("send")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "parent evidence") || !strings.Contains(got, "2 reads · 1 listing") {
		t.Fatalf("default ordering: %s", got)
	}
	s.click("inspect-live")
	u := s.v.UI
	control, _ := u.Bounds("tool-view")
	position, _ := u.Bounds("activity-position")
	if control.Y+control.H/2 != position.Y+position.H/2 {
		t.Fatalf("tool display %v is not in the Activity controls row %v", control, position)
	}
	if got := s.text("tool-view"); got != "Tool calls: In order" {
		t.Fatalf("initial display label: %q", got)
	}
	s.click("tool-view")
	if got := s.text("tool-view"); got != "Tool calls: By tool" {
		t.Fatalf("grouped display label: %q", got)
	}
	if got := s.accessible(); !strings.Contains(got, "▸ read × 2 · 1 failed") || !strings.Contains(got, "list files") {
		t.Fatalf("by tool: %s", got)
	}
	clickNamedRow(t, s, "▸ read × 2")
	got := s.accessible()
	first, second, list := strings.Index(got, "› read alpha.txt"), strings.Index(got, "› read missing.txt"), strings.Index(got, "list files")
	if first < 0 || first >= second || second >= list {
		t.Fatalf("expected reads together in call order: %s", got)
	}
	clickNamedRow(t, s, "› read alpha.txt")
	if !strings.Contains(s.accessible(), "first evidence") {
		t.Fatal("lost child navigation")
	}
	s.click("tool-view")
	if got := s.text("tool-view"); got != "Tool calls: Summary" {
		t.Fatalf("summary display label: %q", got)
	}
	if got := s.accessible(); !strings.Contains(got, "▸ 3 calls · 1 failed") || !strings.Contains(got, "first evidence") {
		t.Fatalf("summary lost pin or counted wrapper: %s", got)
	}
	clickNamedRow(t, s, "▸ 3 calls")
	if got := s.accessible(); strings.Index(got, "list files") > strings.Index(got, "› read missing.txt") {
		t.Fatal("summary changed invocation order", got)
	}
	s.click("draft")
	s.v.UI.TextInput("review again")
	s.frames(2)
	s.click("send")
	s.wait()
	got = s.accessible()
	before, after, ok := strings.Cut(got, "review again")
	if !ok || !strings.Contains(before, "▾ 3 calls") || !strings.Contains(after, "▸ 3 calls") || strings.Contains(got, "6 calls") {
		t.Fatalf("two messages shared a summary or disclosure state: %s", got)
	}
	s.click("new")
	if got := s.text("tool-view"); got != "Tool calls: In order" {
		t.Fatalf("new session inherited another view: %s", got)
	}
}

func TestExtensionCommands(t *testing.T) {
	base := filepath.Join(isolateCommandConfig(t), "zarlcode-desktop", "extensions")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := `{"version":1,"enabled":true,"name":"review-kit","prompts":[{"slug":"draft","text":"Check the change"}],"panels":[{"slug":"files","tools":["write","edit"]}]}`
	if err := os.WriteFile(filepath.Join(base, "review-kit.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	plat, err := platform.New()
	if err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, session.Launch{Root: t.TempDir(), Platform: plat})
	for _, cmd := range []string{"/panel.review-kit.files", "/prompt.review-kit.draft"} {
		s.click("draft")
		s.v.UI.TextInput(cmd)
		s.frames(2)
		s.click("send")
	}
	if s.text("state") != "ready" || s.text("draft") != "Check the change" || s.text("inspect-heading") != "review-kit.files · 0" {
		t.Fatal(s.accessible())
	}
}
