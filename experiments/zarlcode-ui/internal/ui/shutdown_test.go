package ui_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/recovery"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

func openShutdownScreen(t *testing.T, launch session.Launch, gate *ui.ShutdownGate) *screen {
	t.Helper()
	v, err := ui.NewSessionsWithShutdown(launch, session.Luna, "", gate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.UI.Close)
	t.Cleanup(v.Close)
	r, err := f.NewRenderer(1280, 830, 1, v.Theme)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	v.UI.MeasureWidget = r.MeasureWidget
	s := &screen{t: t, v: v, r: r}
	s.frames(5)
	return s
}

func shutdownDescription(s *screen) string {
	w, _ := s.v.UI.Lookup("shutdown-dialog")
	return w.Content
}

func TestNativeShutdownCleanClose(t *testing.T) {
	var gate *ui.ShutdownGate
	var closed int
	gate = ui.NewShutdownGate(func() {
		if !gate.ShouldClose() {
			t.Error("clean close retry did not pass the hook")
		}
		closed++
	}, func() { t.Error("clean close was converted to quit") }, func() { t.Error("clean close asked for a decision") })
	s := openShutdownScreen(t, session.Launch{Root: t.TempDir()}, gate)
	if gate.ShouldClose() || gate.ShouldQuit() || closed != 0 {
		t.Fatal("native request proceeded before the render thread reviewed it")
	}
	s.frames(2)
	if closed != 1 || gate.ShouldClose() || gate.ShouldQuit() {
		t.Fatalf("expected exactly one close approval; close retries = %d", closed)
	}
}

func TestNativeShutdownProtectsBackgroundTabs(t *testing.T) {
	var gate *ui.ShutdownGate
	var reveals, quits int
	gate = ui.NewShutdownGate(func() { t.Error("unexpected native close retry") }, func() {
		if gate.ShouldClose() || !gate.ShouldQuit() || gate.ShouldQuit() {
			t.Error("approval did not permit exactly one app quit")
		}
		quits++
	}, func() { reveals++ })
	p := interactiveStreams{requests: make(chan liveRequest, 1)}
	launch := sessionLaunch(t, p)
	launch.Store = nil
	s := openShutdownScreen(t, launch, gate)
	run := p.start(t, s, "background turn")
	s.click("draft")
	s.v.UI.TextInput("queued work")
	s.click("send")
	s.click("draft")
	s.v.UI.TextInput("private background draft")
	s.click("new")
	if s.text("draft") != "" || s.v.UI.Visible("stop") {
		t.Fatal("test did not move to an idle tab")
	}

	// A native callback need not be on the render thread.
	decision := make(chan bool, 1)
	go func() { decision <- gate.ShouldQuit() }()
	if <-decision || gate.ShouldClose() || gate.ShouldQuit() {
		t.Fatal("an overlapping native request bypassed confirmation")
	}
	s.frames(3)
	if !s.v.UI.Visible("shutdown-dialog") || s.v.UI.Focused() != "shutdown-cancel" {
		t.Fatal("expected a visible confirmation with Cancel focused", s.accessible())
	}
	for _, warning := range []string{"active turns", "queued prompts", "Unsent drafts"} {
		if !strings.Contains(shutdownDescription(s), warning) {
			t.Errorf("missing %q: %s", warning, shutdownDescription(s))
		}
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if s.v.UI.Visible("shutdown-dialog") || quits != 0 {
		t.Fatal("Enter at default focus should cancel")
	}
	select {
	case <-run.ended:
		t.Fatal("cancel interrupted the background provider")
	default:
	}
	s.click("sessions")
	if s.text("draft") != "private background draft" || !strings.Contains(s.text("queue-count"), "queued work") {
		t.Fatal("cancel discarded session data", s.accessible())
	}
	if gate.ShouldQuit() {
		t.Fatal("new quit request bypassed confirmation after cancel")
	}
	s.frames(3)
	s.click("shutdown-confirm")
	if quits != 1 || reveals != 2 || gate.ShouldQuit() {
		t.Fatalf("quit retries = %d, prompts = %d", quits, reveals)
	}
}

func TestNativeShutdownSavesOptedInDraftBeforeClosing(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("HOME", config)
	t.Setenv("AppData", config)
	launch := sessionLaunch(t, nil)
	var gate *ui.ShutdownGate
	var snapshot string
	var closed int
	gate = ui.NewShutdownGate(func() {
		data, err := os.ReadFile(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		var state recovery.State
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		if len(state.Tabs) != 1 || state.Tabs[0].Draft != "private draft before close" {
			t.Fatal("the native retry ran before the draft was saved")
		}
		if !gate.ShouldClose() {
			t.Fatal("saved close did not pass the hook")
		}
		closed++
	}, func() { t.Error("unexpected quit retry") }, func() {})
	s := openShutdownScreen(t, launch, gate)
	s.click("window-recovery")
	s.click("recovery-confirm")
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(configDir, "zarlcode-desktop", "recovery", "*", "window.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("recovery did not opt in: %v, %v", paths, err)
	}
	snapshot = paths[0]
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("private draft before close")
	s.frames(2)

	// A non-empty staging directory makes the real, atomic recovery write
	// fail without permissions tricks, corruption or a mocked saver.
	blocked := filepath.Join(filepath.Dir(snapshot), "pending")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(blocked, "block-write")
	if err := os.WriteFile(child, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if gate.ShouldClose() {
		t.Fatal("close bypassed the draft prompt")
	}
	s.frames(3)
	if got := s.text("shutdown-confirm"); got != "Save drafts and close" {
		t.Fatalf("close action = %q", got)
	}
	s.click("shutdown-confirm")
	if closed != 0 || !strings.Contains(shutdownDescription(s), "drafts were not saved") || s.v.UI.Focused() != "shutdown-cancel" || gate.ShouldClose() {
		t.Fatal("save failure did not keep the window open with a safe default", s.accessible())
	}
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	if s.v.UI.Visible("shutdown-dialog") || s.text("draft") != "private draft before close" {
		t.Fatal("could not dismiss the error and keep the draft")
	}
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	if gate.ShouldClose() {
		t.Fatal("new request bypassed the draft prompt")
	}
	s.frames(3)
	s.click("shutdown-confirm")
	if closed != 1 {
		t.Fatalf("native close retries = %d", closed)
	}
}
