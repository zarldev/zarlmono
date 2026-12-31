package ui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

type writeRequest struct {
	calls   int
	release chan struct{}
	prompts []string
}

func (*writeRequest) Name() string { return "fixture" }
func (p *writeRequest) Complete(ctx context.Context, request llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		p.calls++
		last := request.Messages[len(request.Messages)-1]
		if last.Role == llm.RoleUser {
			p.prompts = append(p.prompts, last.Content)
		}
		switch p.calls {
		case 1:
			yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "p1", Type: "function", Function: llm.ToolCallFunction{Name: "update_plan", Arguments: `{"plan":[{"step":"Create fixture","status":"in_progress"}]}`}}}}, nil)
		case 2:
			yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "w1", Type: "function", Function: llm.ToolCallFunction{Name: "write", Arguments: `{"path":"example.txt","content":"expected"}`}}}}, nil)
		default:
			yield(llm.CompletionChunk{Content: "done"}, nil)
			select {
			case <-p.release:
			case <-ctx.Done():
				return
			}
		}
	}
}

func TestSessionWorkspaceWrite(t *testing.T) {
	provider := &writeRequest{release: make(chan struct{})}
	root := t.TempDir()
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s := engine.NewSettings(store, nil, nil, root)
	for _, key := range []string{prefs.KeyPlanFirst, prefs.KeyEnableMCP, prefs.KeyEnableComputer, prefs.KeyEnableWeb, prefs.KeySpawnEnabled, prefs.KeyDecomposeJudge} {
		if err := s.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, "off"); err != nil {
			t.Fatal(err)
		}
	}
	launch := session.Launch{Root: root, Prepare: func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error) {
		return s, engine.TargetUpdate{Provider: provider, Spec: engine.ProviderSpec{Name: "fixture", Model: "fixture"}, Window: 128000}, nil
	}}
	v, err := ui.NewSessions(launch, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.NewRenderer(1280, 830, 1, v.Theme)
	if err != nil {
		t.Fatal(err)
	}
	u := v.UI
	t.Cleanup(r.Close)
	t.Cleanup(u.Close)
	t.Cleanup(v.Close)
	u.MeasureWidget = r.MeasureWidget
	elapsed := time.Duration(0)
	frame := func(width int) {
		t.Helper()
		elapsed += time.Second / 30
		if err := v.Layout(width, 830); err != nil {
			t.Fatal(err)
		}
		v.Update()
		u.Flush()
		u.Update(elapsed)
		if err := u.Layout(f.Rect{W: float64(width), H: 830}); err != nil {
			t.Fatal(err)
		}
	}
	click := func(id string) {
		t.Helper()
		b, ok := u.Bounds(id)
		if !ok || b.W < 5 || b.H < 5 || !u.Visible(id) {
			t.Fatal("missing", id, b)
		}
		x, y := b.X+b.W/2, b.Y+b.H/2
		u.PointerDown(x, y)
		u.PointerUp(x, y)
		frame(1280)
		frame(1280)
	}
	frame(740)
	frame(740)
	if u.Visible("sessions") {
		t.Fatal("narrow window did not reclaim session sidebar")
	}
	frame(1280)
	frame(1280)
	if !u.Visible("sessions") {
		t.Fatal("sidebar did not return on wide layout")
	}
	click("draft")
	u.TextInput("Create example.txt containing expected")
	frame(1280)
	click("send")
	deadline := time.Now().Add(5 * time.Second)
	text := func(id string) string {
		for _, widget := range u.Inspect() {
			if widget.ID == id {
				return widget.Text
			}
		}
		t.Fatalf("missing %s", id)
		return ""
	}
	for !strings.Contains(text("inspect-heading"), "write  ·  done") && time.Now().Before(deadline) {
		frame(1280)
	}
	if !strings.Contains(text("inspect-heading"), "write  ·  done") {
		t.Fatal("did not receive live write", text("inspect-heading"))
	}
	for _, action := range []string{"activity-diff", "activity-file"} {
		click(action)
		if !strings.Contains(text("inspect-heading"), "recorded  ·  example.txt") || !u.Visible("changed-files") || u.Visible("activity-calls") {
			t.Fatalf("%s did not open the recorded change: %s", action, text("inspect-heading"))
		}
		click("inspect-live")
	}
	click("inspect-plan")
	if text("inspect-heading") != "plan" {
		t.Fatal("missing plan view")
	}
	click("inspect-changes")
	click("inspect-file")
	if !strings.Contains(text("inspect-heading"), "example.txt") {
		t.Fatal("missing recorded edit", text("inspect-heading"))
	}
	click("inspect-live")
	click("inspect-input")
	click("inspect-output")
	click("inspector-toggle")
	for range 8 {
		frame(1280)
	}
	if u.Visible("inspect-body") {
		t.Fatal("inspector did not hide")
	}
	click("inspector-toggle")
	for range 8 {
		frame(1280)
	}
	// A short prompt occupies three rows. Pin the first tool, expand it,
	// then close it again without moving to the tail.
	bounds, _ := u.Bounds("conversation")
	for range 2 {
		x, y := bounds.X+18, bounds.Y+3*24+12
		u.PointerDown(x, y)
		u.PointerUp(x, y)
		frame(1280)
		frame(1280)
	}
	if !strings.Contains(text("inspect-heading"), "write") {
		t.Fatal("tool selection not pinned", text("inspect-heading"))
	}
	click("draft")
	u.TextInput("follow up")
	frame(1280)
	click("send")
	if !strings.Contains(text("queue-count"), "follow up") {
		t.Fatal("did not queue", text("queue-count"))
	}
	click("queue-edit")
	click("queue-save")
	close(provider.release)
	path := filepath.Join(root, "example.txt")
	for v.NextUpdate() >= 0 && time.Now().Before(deadline) {
		frame(1280)
	}
	if v.NextUpdate() >= 0 {
		t.Fatal("tool turn did not finish")
	}
	if len(provider.prompts) != 2 || provider.prompts[1] != "follow up" {
		t.Fatalf("sent prompts: %q", provider.prompts)
	}
	if u.Visible("queue-count") {
		t.Fatal("queue tray still visible")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "expected" {
		t.Fatalf("workspace write: %q, %v", data, err)
	}
}

type revisionModel struct{ step int }

func (*revisionModel) Name() string { return "revisions" }
func (m *revisionModel) Complete(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
	m.step++
	return func(yield func(llm.CompletionChunk, error) bool) {
		var fn llm.ToolCallFunction
		switch m.step {
		case 1:
			fn = llm.ToolCallFunction{Name: "write", Arguments: `{"path":"history.txt","content":"first-revision"}`}
		case 2:
			fn = llm.ToolCallFunction{Name: "read", Arguments: `{"path":"history.txt"}`}
		case 3:
			read := req.Messages[len(req.Messages)-1].Content
			_, after, _ := strings.Cut(read, "1:")
			hash, _, _ := strings.Cut(after, "|")
			fn = llm.ToolCallFunction{Name: "edit", Arguments: `{"path":"history.txt","edits":[{"start_line":1,"start_hash":"` + hash + `","new_string":"second-revision"}]}`}
		default:
			yield(llm.CompletionChunk{Content: "finished"}, nil)
			return
		}
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: fn.Name, Type: "function", Function: fn}}}, nil)
	}
}

func TestRecordedRevisionNavigation(t *testing.T) {
	launch := sessionLaunch(t, &revisionModel{})
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyProgrammaticTools, "off"); err != nil {
		t.Fatal(err)
	}
	live := openScreen(t, launch)
	live.click("start-prompt")
	live.v.UI.TextInput("Update history.txt twice")
	live.frames(2)
	live.click("start-new")
	live.wait()
	checkFirstDiff := func(s *screen) {
		t.Helper()
		if got := s.accessible(); strings.Contains(got, "View diff for history.txt") {
			t.Fatalf("diff action was visible before disclosure: %s", got)
		}
		clickNamedRow(t, s, "▸ ✎ edit history.txt")
		pressCommandKey(t, s, f.KeyRight, f.Modifiers{})
		pinned := s.text("inspect-heading")
		if !strings.HasPrefix(pinned, "edit  ·  done") || !s.v.UI.Visible("activity-follow") {
			t.Fatalf("explicit inspection did not pin the edit: %q", pinned)
		}
		clickNamedRow(t, s, "▸ ✎ write history.txt")
		if got := s.accessible(); strings.Count(got, "View diff for history.txt") != 2 || s.text("inspect-heading") != pinned {
			t.Fatalf("disclosure did not expose both diffs or changed the pin: %s", got)
		}
		clickNamedRow(t, s, "▾ ✎ edit history.txt")
		if got := s.accessible(); strings.Count(got, "View diff for history.txt") != 1 || s.text("inspect-heading") != pinned {
			t.Fatalf("collapse hid the wrong diff or changed the pin: %s", got)
		}
		// Clicking the write's path (outside the button) only focuses its row.
		for _, node := range s.v.UI.AccessibilityTree() {
			if node.Name == "View diff for history.txt" {
				b := node.VisibleBounds
				x, y := b.X+120, b.Y+b.H/2
				s.v.UI.PointerDown(x, y)
				s.v.UI.PointerUp(x, y)
				s.frames(3)
				break
			}
		}
		if got := s.text("inspect-heading"); got != pinned {
			t.Fatalf("click outside the button opened a diff: %q", got)
		}
		pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
		if got := s.accessible(); !strings.Contains(got, "+first-revision") || strings.Contains(got, "+second-revision") {
			t.Fatalf("first diff link opened the wrong revision: %s", got)
		}
		s.click("inspect-live")
		if got := s.text("inspect-heading"); got != pinned || !s.v.UI.Visible("activity-follow") {
			t.Fatalf("diff navigation did not preserve the held call: got %q, want %q", got, pinned)
		}
		clickNamedRow(t, s, "View diff for history.txt")
	}
	checkFirstDiff(live)
	live.click("inspect-file")
	if got := live.accessible(); !strings.Contains(got, "first-revision") || strings.Contains(got, "second-revision") {
		t.Fatalf("file tab lost the recorded revision: %s", got)
	}
	if live.text("revision-label") != "Rev 1/2" {
		t.Fatal("deep link did not select the first revision")
	}
	live.click("revision-newer")
	if got := live.accessible(); live.text("revision-label") != "Rev 2/2" || !strings.Contains(got, "second-revision") || strings.Contains(got, "first-revision") {
		t.Fatal("revision navigation did not keep the file reader", got)
	}
	live.click("revision-older")
	if !strings.Contains(live.accessible(), "first-revision") {
		t.Fatal("file revision not restored")
	}
	live.click("inspect-changes")
	if !strings.Contains(live.accessible(), "+second-revision") {
		t.Fatal("Changes did not return to the latest revision", live.accessible())
	}
	resumed := openScreen(t, launch)
	resumed.click("recent")
	resumed.wait()
	checkFirstDiff(resumed)
	resumed.click("inspect-file")
	if !strings.Contains(resumed.accessible(), "No file snapshot") {
		t.Fatal("restored diff implied a file snapshot", resumed.accessible())
	}
}
