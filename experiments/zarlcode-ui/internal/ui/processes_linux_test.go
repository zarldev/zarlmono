//go:build linux && cgo && ghostty

package ui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type processRequest struct{ started bool }

func (*processRequest) Name() string { return "fixture" }
func (p *processRequest) Complete(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		if p.started {
			yield(llm.CompletionChunk{Content: "Process started"}, nil)
			return
		}
		p.started = true
		arguments := `{"background":true,"command":"echo inspecting http://127.0.0.1:8765; ` +
			`for i in $(seq 1 64); do echo history-$i; done; ` +
			`while [ ! -f follow ]; do sleep .05; done; echo following-line; ` +
			`while [ ! -f detach ]; do sleep .05; done; echo detached-line; ` +
			`while [ ! -f quiet ]; do sleep .05; done; echo reduced-motion-line; ` +
			`while [ ! -f finish ]; do sleep .05; done; echo finished >&2; exit 9"}`
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "job", Type: "function", Function: llm.ToolCallFunction{Name: "bash", Arguments: arguments}}}}, nil)
	}
}

func TestSessionTracksBackgroundProcess(t *testing.T) {
	launch := sessionLaunch(t, &processRequest{})
	s := openScreen(t, launch)
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("Build service")
	s.frames(2)
	s.click("send")
	waitForFrame(t, s, func() bool { return s.text("state") == "ready" && s.text("inspect-processes") == "Processes 1" })
	s.click("new")
	if !strings.Contains(s.accessible(), "Build service, 1 process") || s.v.UI.Visible("workspace-tools") {
		t.Fatal("background work missing or leaked into current session", s.accessible())
	}
	s.click("home")
	s.click("running-only")
	if !strings.Contains(s.accessible(), "Build service") || !strings.Contains(s.text("session-totals"), "1 running") {
		t.Fatal("running filter lost the process-only session", s.accessible())
	}
	for _, name := range []string{"follow", "detach", "quiet", "finish"} {
		if err := os.WriteFile(filepath.Join(launch.Root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s.wait()
	if s.text("session-totals") != "No matching sessions" {
		t.Fatal("exited process remained active in the picker", s.accessible())
	}
}

func TestActivityFollowsOutputUntilScrolledUp(t *testing.T) {
	launch := sessionLaunch(t, &processRequest{})
	launch.Store = nil
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("draft")
	u.TextInput("Watch the output")
	s.frames(2)
	s.click("send")
	body, _ := u.Lookup("inspect-body")
	end := func() float64 { return body.ContentHeight - body.Bounds.H }
	waitForFrame(t, s, func() bool { return s.text("state") == "ready" && end() > 0 })
	s.frames(1) // The first result can also change the toolbar height.
	if body.ScrollY != end() {
		t.Fatalf("initial activity offset %v, want end %v", body.ScrollY, end())
	}
	advance := func(name string) {
		t.Helper()
		before := body.ContentHeight
		if err := os.WriteFile(filepath.Join(launch.Root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
		waitForFrame(t, s, func() bool { return body.ContentHeight > before })
	}
	advance("follow")
	if body.ScrollY != end() {
		t.Fatalf("new output not followed: %v, want %v", body.ScrollY, end())
	}
	bookmark := end() - 80
	if err := u.ScrollTo("inspect-body", 0, bookmark); err != nil {
		t.Fatal(err)
	}
	advance("detach")
	if body.ScrollY != bookmark {
		t.Fatalf("new output moved the reader from %v to %v", bookmark, body.ScrollY)
	}
	if err := u.ScrollTo("inspect-body", 0, end()); err != nil {
		t.Fatal(err)
	}
	advance("quiet")
	if body.ScrollY != end() {
		t.Fatalf("follow did not resume: %v, want %v", body.ScrollY, end())
	}
	if err := os.WriteFile(filepath.Join(launch.Root, "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.wait()
}

func TestProcessInspector(t *testing.T) {
	launch := sessionLaunch(t, &processRequest{})
	launch.Store = nil
	s := openScreen(t, launch)
	s.click("draft")
	s.v.UI.TextInput("Start the background process")
	s.frames(2)
	s.click("send")
	deadline := time.Now().Add(5 * time.Second)
	for s.text("state") != "ready" && time.Now().Before(deadline) {
		s.frames(1)
	}
	if got := s.text("inspect-processes"); got != "Processes 1" {
		t.Fatalf("live tab process count = %q", got)
	}
	for s.text("inspect-preview") != "Preview ·" && time.Now().Before(deadline) {
		s.frames(1)
	}
	if s.text("inspect-preview") != "Preview ·" || len(s.v.UI.SystemWebViews()) != 0 {
		t.Fatal("expected address hint without automatic navigation")
	}
	s.click("hide-inspector")
	if !s.v.UI.Visible("running-processes") || s.text("running-processes") != "Processes 1" {
		t.Fatal("collapsed inspector lost the running process", s.accessible())
	}
	s.click("running-processes")
	if s.v.UI.Visible("running-processes") || !s.v.UI.Visible("process-list") || !strings.Contains(s.accessible(), "running, PID ") {
		t.Fatal("process shortcut did not reveal running process details", s.accessible())
	}
	if b, ok := s.v.UI.Bounds("process-list"); !ok || b.H < 40 || b.H > 60 {
		t.Fatalf("single process should occupy one row, got %v", b)
	}
	s.click("inspect-live")
	s.click("activity-logs")
	if !strings.Contains(s.text("inspect-heading"), "running") || !s.v.UI.Visible("process-list") {
		t.Fatal("call did not open its process logs", s.accessible())
	}
	s.click("inspect-preview")
	if views := s.v.UI.SystemWebViews(); len(views) != 0 {
		t.Fatalf("viewing the preview hint navigated automatically: %v", views)
	}
	s.click("preview-go")
	if views := s.v.UI.SystemWebViews(); len(views) != 1 || views[0].Props.URL != "http://127.0.0.1:8765" {
		t.Fatalf("missing process URL: %v", views)
	}
	s.click("inspect-processes")
	if !strings.Contains(s.text("inspect-heading"), "running") || !s.v.UI.Visible("process-list") {
		t.Fatal("missing running process", s.text("inspect-heading"))
	}
	initial, _ := s.v.UI.Bounds("inspector")
	s.click("expand-inspector")
	wide, _ := s.v.UI.Bounds("inspector")
	if wide.W <= initial.W {
		t.Fatalf("inspector width did not expand: %.1f -> %.1f", initial.W, wide.W)
	}
	s.capture("desktop-processes")
	signal := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(launch.Root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	u := s.v.UI
	logScroll := func() f.ScrollState {
		t.Helper()
		state, err := u.ScrollState("inspect-body")
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	settled := func() bool {
		u.StepScroll(1.0 / 60)
		return !logScroll().Active
	}
	if logScroll().Offset.Y <= 0 || u.Visible("process-new-output") {
		t.Fatal("opening the log did not show the end without a catch-up button")
	}
	bottom := logScroll().Offset.Y
	signal("follow")
	waitForFrame(t, s, func() bool { return logScroll().Active })
	u.StepScroll(1.0 / 60)
	if got := logScroll().Offset.Y; got <= bottom || got >= bottom+22 || u.Visible("process-new-output") {
		t.Fatalf("following did not ease one line from %v, current offset %v", bottom, got)
	}
	waitForFrame(t, s, settled)
	bottom = logScroll().Offset.Y
	// Even a small scroll back pauses follow, and position alone doesn't
	// advertise unread output until the process actually writes something.
	up := bottom - 10
	if err := u.ScrollTo("inspect-body", 0, up); err != nil {
		t.Fatal(err)
	}
	s.frames(2)
	if u.Visible("process-new-output") {
		t.Fatal("scrolling up alone showed a new-output button")
	}
	signal("detach")
	waitForFrame(t, s, func() bool { return u.Visible("process-new-output") })
	if got := logScroll(); got.Offset.Y != up || got.Active {
		t.Fatalf("new output moved a detached viewport: %+v, want offset %v", got, up)
	}
	s.click("process-new-output")
	if got := logScroll(); got.Offset.Y != up || !got.Active {
		t.Fatalf("catch-up did not start a smooth scroll: %+v", got)
	}
	logBounds, _ := u.Bounds("inspect-body")
	u.Wheel(logBounds.X+logBounds.W/2, logBounds.Y+logBounds.H/2, 0, -120)
	waitForFrame(t, s, settled)
	if got := logScroll().Offset.Y; got >= up || !u.Visible("process-new-output") {
		t.Fatalf("manual scroll did not interrupt catch-up: %v, previous offset %v", got, up)
	}
	s.click("process-new-output")
	waitForFrame(t, s, func() bool { return settled() && !u.Visible("process-new-output") })
	if got := logScroll().Offset.Y; got <= bottom {
		t.Fatalf("catch-up did not reach new output: %v <= %v", got, bottom)
	}
	u.ReducedMotion = true
	if err := u.ScrollTo("inspect-body", 0, up); err != nil {
		t.Fatal(err)
	}
	signal("quiet")
	waitForFrame(t, s, func() bool { return u.Visible("process-new-output") })
	s.click("process-new-output")
	if got := logScroll(); got.Offset.Y <= bottom || got.Active || u.Visible("process-new-output") {
		t.Fatalf("reduced motion did not catch up immediately: %+v", got)
	}
	u.ReducedMotion = false
	if err := u.ScrollTo("inspect-body", 0, up); err != nil {
		t.Fatal(err)
	}
	signal("finish")
	waitForFrame(t, s, func() bool { return strings.Contains(s.text("inspect-heading"), "exit 9") })
	if got := logScroll(); got.Offset.Y != up || got.Active || !u.Visible("process-new-output") {
		t.Fatalf("exit did not preserve detached scroll and advertise its final output: %+v", got)
	}
	s.click("inspect-plan")
	s.click("hide-inspector")
	s.wait()
	if s.v.UI.Visible("running-processes") {
		t.Fatal("exited process still advertised in the footer")
	}
	s.click("inspector-toggle")
	if got := s.text("inspect-processes"); got != "Processes" {
		t.Fatalf("plan tab process count after exit = %q", got)
	}
	if s.text("inspect-preview") != "Preview" {
		t.Fatal("exited process still advertised")
	}
	s.click("inspector-tools")
	s.click("inspect-processes")
	if !strings.Contains(s.text("inspect-heading"), "exit 9") {
		t.Fatal("exit status not refreshed", s.text("inspect-heading"))
	}
	if got := logScroll(); got.Offset.Y != up || !u.Visible("process-new-output") {
		t.Fatalf("returning to the failed log reset the detached reader: %+v", got)
	}
	s.click("process-new-output")
	waitForFrame(t, s, settled)
	if !strings.Contains(s.accessible(), "stderr  finished") {
		t.Fatal("catching up to failed log did not show final stderr", s.accessible())
	}
	s.click("expand-inspector")
	s.click("terminal")
	if !s.v.UI.Visible("terminal-pane") || !s.v.UI.Visible("draft") {
		t.Fatal("terminal not docked next to composer")
	}
	s.frames(5)
	if s.v.UI.Focused() != "terminal-screen" {
		t.Fatal("shell didn't start")
	}
	s.v.UI.TextInput("export ZARLCODE_PANE=retained")
	s.frames(1)
	s.v.UI.KeyDown(f.KeyEnter, false)
	s.v.UI.KeyUp(f.KeyEnter, false)
	s.frames(3)
	s.click("inspect-live")
	s.click("terminal")
	s.v.UI.FocusWidget("terminal-screen")
	s.v.UI.TextInput("printf %s \"$ZARLCODE_PANE\" > retained")
	s.frames(1)
	s.v.UI.KeyDown(f.KeyEnter, false)
	s.v.UI.KeyUp(f.KeyEnter, false)
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.frames(1)
		out, _ := os.ReadFile(filepath.Join(launch.Root, "retained"))
		if string(out) == "retained" {
			return
		}
		<-tick.C
	}
	t.Fatal("PTY state lost on tab change")
}

// Each turn launches one job so activity order and process order differ.
type processLinkRequest struct{ replies int }

func (*processLinkRequest) Name() string { return "fixture" }

func (p *processLinkRequest) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		p.replies++
		var args string
		switch p.replies {
		case 1:
			args = `{"background":true,"command":"echo http://127.0.0.1:8761/first; for i in $(seq 1 64); do echo first-$i; done; while [ ! -f release ]; do sleep .05; done"}`
		case 3:
			args = `{"background":true,"command":"echo http://127.0.0.1:8762/second; for i in $(seq 1 64); do echo second-$i; done; while [ ! -f release ]; do sleep .05; done"}`
		default:
			yield(llm.CompletionChunk{Content: "Process started"}, nil)
			return
		}
		// Reuse the provider ID to ensure navigation uses the occurrence and process ID.
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "job", Type: "function", Function: llm.ToolCallFunction{Name: "bash", Arguments: args}}}}, nil)
	}
}

func TestProcessInspectorLinks(t *testing.T) {
	launch := sessionLaunch(t, &processLinkRequest{})
	launch.Store = nil
	s := openScreen(t, launch)
	t.Cleanup(func() {
		if err := os.WriteFile(filepath.Join(launch.Root, "release"), nil, 0600); err != nil {
			t.Error(err)
		}
	})
	u := s.v.UI
	for index, prompt := range []string{"Start first job", "Start second job"} {
		s.click("draft")
		u.TextInput(prompt)
		s.frames(2)
		s.click("send")
		want := []string{"Processes 1", "Processes 2"}[index]
		waitForFrame(t, s, func() bool { return s.text("state") == "ready" && s.text("inspect-processes") == want })
	}
	s.click("inspect-live")
	s.click("activity-logs")
	second := s.text("inspect-heading")
	if !strings.Contains(second, "PID ") {
		t.Fatal("launching call did not open its process log", second)
	}
	selectJob := func(index int) {
		t.Helper()
		b, ok := u.Bounds("process-list")
		if !ok || b.H < 90 {
			t.Fatalf("expected two process rows, got %v", b)
		}
		x, y := b.X+5, b.Y+float64(index)*b.H/2+12
		u.PointerDown(x, y)
		u.PointerUp(x, y)
		s.frames(3)
	}
	selectJob(1)
	first := s.text("inspect-heading")
	if first == second || !strings.Contains(first, "PID ") {
		t.Fatal("failed to select the older process", first, second)
	}
	waitForFrame(t, s, func() bool { return u.Visible("process-preview") && u.Visible("process-launch-call") })
	if len(u.SystemWebViews()) != 0 {
		t.Fatal("detected addresses opened without a click")
	}
	const bookmark = 53
	if err := u.ScrollTo("inspect-body", 0, bookmark); err != nil {
		t.Fatal(err)
	}
	s.frames(2)
	s.click("process-launch-call")
	if !strings.Contains(s.text("inspect-heading"), "#1") || u.Visible("process-preview") {
		t.Fatal("older process did not open its own launching call", s.text("inspect-heading"))
	}
	s.click("activity-logs")
	if got := s.text("inspect-heading"); got != first {
		t.Fatalf("older launch returned to %q, want %q", got, first)
	}
	open := func(want string) {
		t.Helper()
		waitForFrame(t, s, func() bool { return u.Visible("process-preview") })
		s.click("process-preview")
		views := u.SystemWebViews()
		if len(views) != 1 || views[0].Props.URL != want || !u.Visible("preview-process-logs") {
			t.Fatalf("preview %q not open with its original process link: %v", want, views)
		}
	}
	open("http://127.0.0.1:8761/first")
	// Change the process selection while another process's preview remains loaded.
	s.click("inspect-processes")
	selectJob(0)
	if got := s.text("inspect-heading"); got != second {
		t.Fatalf("newer process log = %q, want %q", got, second)
	}
	s.click("inspect-preview")
	s.click("preview-process-logs")
	if got := s.text("inspect-heading"); got != first {
		t.Fatalf("preview returned to %q, want its original %q", got, first)
	}
	state, err := u.ScrollState("inspect-body")
	if err != nil || state.Offset.Y != bookmark {
		t.Fatalf("older reader offset = %v, want %d: %v", state.Offset.Y, bookmark, err)
	}
	selectJob(0)
	open("http://127.0.0.1:8762/second")
	s.click("preview-process-logs")
	s.click("process-launch-call")
	if !strings.Contains(s.text("inspect-heading"), "#2") {
		t.Fatal("newer process did not open its own launching call", s.text("inspect-heading"))
	}
}
