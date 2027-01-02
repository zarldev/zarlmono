package ui_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type wrappedEditFixture struct{ step int }

func (*wrappedEditFixture) Name() string { return "wrapped-edit" }
func (m *wrappedEditFixture) Complete(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
	m.step++
	return func(yield func(llm.CompletionChunk, error) bool) {
		var id, script string
		switch m.step {
		case 1:
			id = "inspect"
			script = `emit(call('read',{'path':'target.txt'}))`
		case 2:
			id = "update"
			result := req.Messages[len(req.Messages)-1].Content
			_, anchor, _ := strings.Cut(result, "1:")
			hash, _, _ := strings.Cut(anchor, "|")
			script = `emit(call('edit',{'path':'target.txt','edits':[{'start_line':1,'start_hash':'` + hash + `','new_string':'after'}]}))`
		default:
			yield(llm.CompletionChunk{Content: "finished"}, nil)
			return
		}
		args, err := json.Marshal(map[string]string{"script": script})
		if err != nil {
			yield(llm.CompletionChunk{}, err)
			return
		}
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: id, Type: "function", Function: llm.ToolCallFunction{Name: "program", Arguments: string(args)}}}}, nil)
	}
}

func TestSingleWrappedEdit(t *testing.T) {
	launch := sessionLaunch(t, &wrappedEditFixture{})
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyProgramEdit, "on"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(launch.Root, "target.txt"), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(s *screen) {
		t.Helper()
		got := s.accessible()
		if strings.Count(got, "▸ ✎ edit target.txt") != 1 || strings.Contains(got, "View diff for target.txt") || s.v.UI.Visible("activity-calls") {
			t.Fatalf("expected one collapsed edit and no diff action: %s", got)
		}
		if !strings.HasPrefix(s.text("inspect-heading"), "edit  ·  done") {
			t.Fatalf("inspector selected wrapper: %s", got)
		}
		s.click("activity-parent")
		if !strings.HasPrefix(s.text("inspect-heading"), "tool batch") {
			t.Fatal("wrapper result inaccessible")
		}
		s.click("activity-follow")
		clickNamedRow(t, s, "▸ ✎ edit target.txt")
		if got := s.accessible(); !strings.Contains(got, "▾ ✎ edit target.txt") || strings.Count(got, "View diff for target.txt") != 1 {
			t.Fatalf("expanded edit did not expose its diff action: %s", got)
		}
		clickNamedRow(t, s, "View diff for target.txt")
		if !strings.Contains(s.accessible(), "+after") {
			t.Fatalf("wrong diff: %s", s.accessible())
		}
		clickNamedRow(t, s, "▾ ✎ edit target.txt")
		if got := s.accessible(); strings.Contains(got, "View diff for target.txt") || !strings.Contains(got, "+after") {
			t.Fatalf("collapse should hide the action without closing the inspector: %s", got)
		}
	}
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("Edit target.txt")
	s.frames(2)
	s.click("start-new")
	s.wait()
	check(s)
	resumed := openScreen(t, launch)
	resumed.click("recent")
	resumed.wait()
	check(resumed)
}

type groupedEditsModel struct{ step int }

func (*groupedEditsModel) Name() string { return "grouped-edits" }

func (m *groupedEditsModel) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	m.step++
	return func(yield func(llm.CompletionChunk, error) bool) {
		if m.step != 1 {
			yield(llm.CompletionChunk{Content: "finished"}, nil)
			return
		}
		script := `for path, body in [('alpha.txt', 'first edit'), ('beta.txt', 'second edit')]:
  line = call('read', {'path': path})['data'].splitlines()[0]
  hash = line.split('|')[0].split(':')[1]
  emit(call('edit', {'path': path, 'edits': [{'start_line': 1, 'start_hash': hash, 'new_string': body}]}))`
		args, err := json.Marshal(map[string]string{"script": script})
		if err != nil {
			yield(llm.CompletionChunk{}, err)
			return
		}
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "edits", Type: "function", Function: llm.ToolCallFunction{Name: "program", Arguments: string(args)}}}}, nil)
	}
}

func TestGroupedEditDisclosurePreservesFilePin(t *testing.T) {
	launch := sessionLaunch(t, &groupedEditsModel{})
	for _, file := range []string{"alpha.txt", "beta.txt"} {
		if err := os.WriteFile(filepath.Join(launch.Root, file), []byte("before\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyProgramEdit, "on"); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("Edit two files")
	s.frames(2)
	s.click("start-new")
	s.wait()
	s.click("inspect-changes")
	clickNamedRow(t, s, "alpha.txt")
	if got := s.text("inspect-heading"); !strings.HasSuffix(got, "alpha.txt") {
		t.Fatalf("did not select first path: %q", got)
	}
	for i, fold := range []string{"▸ 2 reads · 2 edits", "▸ edit × 2", "▸ 4 calls"} {
		if i > 0 {
			s.click("inspect-live")
			s.click("tool-view")
		}
		clickNamedRow(t, s, fold)
		if got := s.accessible(); !strings.Contains(got, "▸ ✎ edit beta.txt") || strings.Contains(got, "View diff for ") {
			t.Fatalf("expanding %q should leave the edits collapsed: %s", fold, got)
		}
		clickNamedRow(t, s, "▸ ✎ edit beta.txt")
		if got := s.accessible(); strings.Contains(got, "View diff for alpha.txt") || strings.Count(got, "View diff for beta.txt") != 1 {
			t.Fatalf("disclosure opened the wrong action in %q: %s", fold, got)
		}
		clickNamedRow(t, s, "View diff for beta.txt")
		if got := s.text("inspect-heading"); got != "recorded  ·  beta.txt" || !strings.Contains(s.accessible(), "+second edit") {
			t.Fatalf("wrong recording in %q: %q", fold, got)
		}
		clickNamedRow(t, s, "▾ ✎ edit beta.txt")
		if got := s.accessible(); strings.Contains(got, "View diff for ") {
			t.Fatalf("collapse did not hide the action in %q: %s", fold, got)
		}
		s.click("inspect-changes")
		if got := s.text("inspect-heading"); !strings.HasSuffix(got, "alpha.txt") {
			t.Fatalf("opening a recording replaced the file pin in %q: %q", fold, got)
		}
	}
}

type batchFixture struct {
	turn      int
	firstArgs string
}

func (*batchFixture) Name() string { return "batch-fixture" }
func (m *batchFixture) Complete(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	m.turn++
	return func(yield func(llm.CompletionChunk, error) bool) {
		var args string
		switch m.turn {
		case 1:
			args = `{"script":"a=call('read',{'path':'Alpha.txt'})\nb=call('read',{'path':'Beta.txt'})\nemit('wrapper result')"}`
			if m.firstArgs != "" {
				args = m.firstArgs
			}
		case 3:
			args = `{"script":"emit(call('read',{'path':'Gamma.txt'}))"}`
		default:
			yield(llm.CompletionChunk{Content: "done"}, nil)
			return
		}
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "batch", Type: "function", Function: llm.ToolCallFunction{Name: "program", Arguments: args}}}}, nil)
	}
}

func TestActivityReportsUndispatchedCommands(t *testing.T) {
	if _, ok := any(runner.ToolFailed{}).(interface{ NestedCallSkipped() bool }); !ok {
		t.Skip("standalone runner lacks nested dispatch measurements")
	}
	const args = `{"script":"emit(call_many([{'name':'bash','args':{'command':'pwd','timeout_seconds':180}},{'name':'bash','args':{'command':'git status'}}]))"}`
	launch := sessionLaunch(t, &batchFixture{firstArgs: args})
	settings, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyProgramForegroundBash, "on"); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("Check the workspace")
	s.frames(2)
	s.click("start-new")
	s.wait()
	got := strings.Join(strings.Fields(s.accessible()), " ")
	if !strings.Contains(got, "program failed · 2 skipped") || !strings.Contains(got, "git status · skipped") || strings.Contains(got, "2 failed") {
		t.Fatalf("expected a failed program and two skipped commands: %s", got)
	}
}

func TestActivityFollowsBatchCalls(t *testing.T) {
	args, err := json.Marshal(map[string]string{"script": strings.Repeat("call('read', {'path':'Alpha.txt'})\n", 6) + "emit('batch complete')"})
	if err != nil {
		t.Fatal(err)
	}
	launch := sessionLaunch(t, &batchFixture{firstArgs: string(args)})
	if err := os.WriteFile(filepath.Join(launch.Root, "Alpha.txt"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("inspect a long batch")
	s.frames(2)
	s.click("start-new")
	s.wait()
	calls, _ := s.v.UI.Lookup("activity-calls")
	if end := calls.ContentHeight - calls.Bounds.H; end <= 0 || calls.ScrollY != end {
		t.Fatalf("batch offset %v, want end %v", calls.ScrollY, end)
	}
	if !strings.Contains(s.accessible(), "batch complete") || s.v.UI.Visible("activity-follow") {
		t.Fatal("scrolling to the last call displaced the program result")
	}
}

func TestActivityFailureAndResume(t *testing.T) {
	launch := sessionLaunch(t, &batchFixture{})
	// The second child fails, but the program deliberately returns its own result.
	if err := os.WriteFile(filepath.Join(launch.Root, "Alpha.txt"), []byte("Alpha result"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("inspect files")
	s.frames(2)
	s.click("start-new")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "▾ 2 reads · 1 failed") || !strings.Contains(got, "▾ read Beta.txt") || !strings.Contains(got, "wrapper result") {
		t.Fatalf("lost child failure or wrapper: %.1100s", got)
	}
	resumed := openScreen(t, launch)
	resumed.click("recent")
	resumed.wait()
	if got := resumed.accessible(); !strings.Contains(got, "▾ 2 reads · 1 failed") || !strings.Contains(got, "▾ read Beta.txt") || !resumed.v.UI.Visible("activity-calls") {
		t.Fatalf("lost group on resume: %.1100s", got)
	}
	b, _ := resumed.v.UI.Bounds("activity-calls")
	resumed.v.UI.PointerDown(b.X+12, b.Y+64)
	resumed.v.UI.PointerUp(b.X+12, b.Y+64)
	resumed.frames(3)
	if !strings.Contains(resumed.text("inspect-heading"), "failed") || !resumed.v.UI.Visible("activity-parent") {
		t.Fatal("restored child cannot be inspected", resumed.text("inspect-heading"))
	}
}

func TestActivityNavigation(t *testing.T) {
	launch := sessionLaunch(t, &batchFixture{})
	for _, name := range []string{"Alpha", "Beta", "Gamma"} {
		if err := os.WriteFile(filepath.Join(launch.Root, name+".txt"), []byte(name+" result"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("skip")
	send := func() { s.click("draft"); u.TextInput("inspect files"); s.frames(2); s.click("send"); s.wait() }
	send()
	if got := s.accessible(); !strings.Contains(got, "▸ 2 reads · done") || !strings.Contains(got, "wrapper result") || !u.Visible("activity-calls") {
		t.Fatalf("missing collapsed summary or parent: %.1300s", got)
	}
	selectRow := func(index int) {
		t.Helper()
		b, ok := u.Bounds("activity-calls")
		if !ok || b.H < float64(index+1)*26 {
			t.Fatalf("batch list bounds: %v", b)
		}
		x, y := b.X+18, b.Y+float64(index)*26+10
		u.PointerDown(x, y)
		u.PointerUp(x, y)
		s.frames(4)
	}
	selectRow(1)
	if got := s.accessible(); !strings.Contains(got, "Alpha result") || strings.Contains(got, "Beta result") {
		t.Fatalf("first child: %.1200s", got)
	}
	selectRow(2)
	if got := s.accessible(); !strings.Contains(got, "Beta result") || strings.Contains(got, "Alpha result") {
		t.Fatalf("second child: %.1200s", got)
	}
	s.click("inspector-tools")
	for _, id := range []string{"inspect-live", "inspect-plan", "inspect-changes", "inspect-processes", "inspect-preview", "activity-parent", "activity-follow"} {
		if b, ok := u.Bounds(id); !ok || b.W < 30 || b.X+b.W > 1280 {
			t.Errorf("%s clipped at normal width: %v", id, b)
		}
	}
	s.capture("desktop-activity-child")
	s.click("activity-parent")
	if !strings.Contains(s.accessible(), "wrapper result") {
		t.Fatal("cannot return to parent result")
	}
	selectRow(2)
	s.click("inspect-plan")
	s.click("inspect-live")
	if !strings.Contains(s.accessible(), "Beta result") {
		t.Fatal("changing tabs lost held child")
	}
	send()
	if !strings.Contains(s.text("activity-position"), "new activity") || !strings.Contains(s.accessible(), "Beta result") {
		t.Fatalf("follow-up stole selection: %s", s.text("activity-position"))
	}
	s.click("activity-follow")
	if !strings.Contains(s.accessible(), "Gamma result") || u.Visible("activity-follow") {
		t.Fatalf("follow did not return to current group: %.1200s", s.accessible())
	}
	// Inspect an earlier batch without unfolding it or disturbing the tail.
	b, _ := u.Bounds("conversation")
	u.PointerDown(b.X+18, b.Y+3*24+10)
	u.PointerUp(b.X+18, b.Y+3*24+10)
	s.frames(3)
	if !strings.Contains(s.accessible(), "Gamma result") {
		t.Fatal("disclosure changed the inspector")
	}
	u.KeyDown(f.KeyRight, false)
	u.KeyUp(f.KeyRight, false)
	s.frames(3)
	if !strings.Contains(s.accessible(), "wrapper result") {
		t.Fatal("keyboard inspection missed parent", s.text("inspect-heading"))
	}
	s.click("expand-inspector")
	s.capture("desktop-activity-batch")
	if !strings.Contains(s.accessible(), "wrapper result") {
		t.Fatal("resize lost selection")
	}
	if err := s.v.Layout(640, 540); err != nil {
		t.Fatal(err)
	}
	u.Flush()
	u.Update(s.elapsed)
	if err := u.Layout(f.Rect{W: 640, H: 540}); err != nil {
		t.Fatal(err)
	}
	if err := u.KeyDownWithModifiers(f.KeyJ, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyJ, false)
	u.Flush()
	u.Update(s.elapsed)
	if err := u.Layout(f.Rect{W: 640, H: 540}); err != nil {
		t.Fatal(err)
	}
	if !u.Visible("activity-calls") || !strings.Contains(s.accessible(), "wrapper result") {
		t.Fatal("narrow layout lost parent")
	}
	if b, _ := u.Bounds("inspect-body"); b.H < 60 || b.X+b.W > 640 {
		t.Fatalf("clipped narrow inspector: %v", b)
	}
}
