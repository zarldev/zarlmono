package ui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestOrderedReadDisclosure(t *testing.T) {
	launch := sessionLaunch(t, runFixture{})
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.TurnStarted{TurnID: "t"},
		transcript.ToolStarted{TurnID: "t", ExecutionID: "a", ToolID: "a", Name: "read", Input: `{"path":"alpha.go"}`},
		transcript.ToolFinished{ExecutionID: "a", ToolID: "a"},
		transcript.ToolStarted{TurnID: "t", ExecutionID: "b", ToolID: "b", Name: "read", Input: `{"path":"beta.go"}`},
		transcript.ToolFinished{ExecutionID: "b", ToolID: "b"},
		transcript.ToolStarted{TurnID: "t", ExecutionID: "c", ToolID: "c", Name: "read", Input: `{"path":"missing.go"}`},
		transcript.ToolFinished{ExecutionID: "c", ToolID: "c", Failed: true, FailureKind: "missing fixture"},
		transcript.TurnFinished{TurnID: "t"},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	record := db.SessionRecord{ID: "reads", Workspace: launch.Root, Label: "Inspect files", Model: "fixture", CreatedAt: time.Now()}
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
	s.click("inspect-plan")
	if got := s.accessible(); !strings.Contains(got, "▸ read × 2 · done") || strings.Contains(got, "▸ read · done") || !strings.Contains(got, "failed missing fixture") {
		t.Fatal("only successful reads should be grouped", got)
	}
	clickNamedRow(t, s, "▾ read · failed")
	clickNamedRow(t, s, "▸ read × 2")
	if got := s.accessible(); strings.Count(got, "▸ read · done") != 2 || strings.Contains(got, "failed missing fixture") || s.text("inspect-heading") != "plan" {
		t.Fatal("manual disclosures lost or inspector changed", got)
	}
}

func TestToolRowsDoNotRepeatStatus(t *testing.T) {
	launch := sessionLaunch(t, runFixture{})
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.TurnStarted{TurnID: "t"},
		transcript.ToolStarted{TurnID: "t", ExecutionID: "empty", ToolID: "empty", Name: "ls"},
		transcript.ToolFinished{ExecutionID: "empty", ToolID: "empty"},
		transcript.ToolStarted{TurnID: "t", ExecutionID: "check", ToolID: "check", Name: "bash"},
		transcript.ToolOutputUpdated{ExecutionID: "check", ToolID: "check", Output: "compiled packages\nsecond line\n[exit 0]"},
		transcript.ToolFinished{ExecutionID: "check", ToolID: "check"},
		transcript.ToolStarted{TurnID: "t", ExecutionID: "status", ToolID: "status", Name: "bash"},
		transcript.ToolOutputUpdated{ExecutionID: "status", ToolID: "status", Output: "[exit 0]"},
		transcript.ToolFinished{ExecutionID: "status", ToolID: "status"},
		transcript.TurnFinished{TurnID: "t"},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	record := db.SessionRecord{ID: "quiet-tools", Workspace: launch.Root, Label: "Recorded commands", Model: "fixture", CreatedAt: time.Now()}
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
	s.click("inspect-plan")
	clickNamedRow(t, s, "▸ 2 commands")
	clickNamedRow(t, s, "▸ ≡ list files")
	clickNamedRow(t, s, "▸ shell")
	if got := s.accessible(); !strings.Contains(got, "compiled packages") || strings.Contains(got, "second line") {
		t.Fatal("expected a short preview of the command output, not its exit footer", got)
	}
	pressCommandKey(t, s, f.KeyRight, f.Modifiers{})
	if got := s.accessible(); !strings.Contains(got, "second line") || !strings.Contains(got, "[exit 0]") {
		t.Fatal("Inspect lost recorded output", got)
	}
	clickNamedRow(t, s, "▸ shell")
	for _, node := range s.v.UI.AccessibilityTree() {
		if strings.HasPrefix(node.WidgetID, "conversation::a11y:row:") {
			switch strings.TrimSpace(node.Name) {
			case "done", "[exit 0]", "exit 0":
				t.Errorf("status repeated on its own line: %q", node.Name)
			}
		}
	}
}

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
	if got := s.accessible(); !strings.Contains(got, "▾ read × 2 · 1 failed") || !strings.Contains(got, "list files") {
		t.Fatalf("by tool: %s", got)
	}
	clickNamedRow(t, s, "▾ read × 2")
	if strings.Contains(s.accessible(), "▾ read missing.txt") {
		t.Fatal("manual collapse was ignored")
	}
	clickNamedRow(t, s, "▸ read × 2")
	got := s.accessible()
	first, second, list := strings.Index(got, "▸ read alpha.txt"), strings.Index(got, "▾ read missing.txt"), strings.Index(got, "list files")
	if first < 0 || first >= second || second >= list {
		t.Fatalf("expected reads together in call order: %s", got)
	}
	clickNamedRow(t, s, "▸ read alpha.txt")
	if got := s.accessible(); !strings.Contains(got, "▾ read alpha.txt") || !strings.Contains(got, "parent evidence") || u.Visible("activity-follow") {
		t.Fatal("inline expansion moved the inspector", got)
	}
	s.capture("desktop-inline-tools")
	pressCommandKey(t, s, f.KeyRight, f.Modifiers{})
	if !strings.Contains(s.accessible(), "first evidence") || !u.Visible("activity-follow") {
		t.Fatal("Right arrow did not inspect the child", s.accessible())
	}
	s.click("tool-view")
	if got := s.text("tool-view"); got != "Tool calls: Summary" {
		t.Fatalf("summary display label: %q", got)
	}
	if got := s.accessible(); !strings.Contains(got, "▾ 3 calls · 1 failed") || !strings.Contains(got, "first evidence") {
		t.Fatalf("summary lost pin or counted wrapper: %s", got)
	}
	if got := s.accessible(); strings.Index(got, "list files") > strings.Index(got, "▾ read missing.txt") {
		t.Fatal("summary changed invocation order", got)
	}
	clickNamedRow(t, s, "▾ 3 calls")
	s.click("draft")
	s.v.UI.TextInput("review again")
	s.frames(2)
	s.click("send")
	s.wait()
	got = s.accessible()
	before, after, ok := strings.Cut(got, "review again")
	if !ok || !strings.Contains(before, "▸ 3 calls") || !strings.Contains(after, "▾ 3 calls") || strings.Contains(got, "6 calls") {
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
