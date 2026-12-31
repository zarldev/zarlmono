//go:build linux && cgo && ghostty

package ui_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
)

func TestMain(m *testing.M) {
	sandbox.ExecShim()
	if root := os.Getenv("ZARLCODE_PREVIEW_FIXTURE"); root != "" {
		if err := nativePreview(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestTerminalInputIsLocal(t *testing.T) {
	root := t.TempDir()
	v, err := ui.NewSessions(session.Launch{Root: root}, "fixture", "")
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
	if err := v.Layout(1280, 830); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Duration(0)
	frame := func() {
		t.Helper()
		elapsed += 33 * time.Millisecond
		v.Update()
		u.Flush()
		u.Update(elapsed)
		if err := u.Layout(f.Rect{W: 1280, H: 830}); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	frame()
	if err := u.KeyDownWithModifiers(f.KeyT, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyT, false)
	for range 12 {
		frame()
	}
	if !u.Visible("terminal-screen") || u.Focused() != "terminal-screen" {
		t.Fatal("terminal did not open")
	}
	u.TextInput("printf local > terminal-check")
	frame()
	u.KeyDown(f.KeyEnter, false)
	u.KeyUp(f.KeyEnter, false)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(3 * time.Second)
	for {
		frame()
		if body, err := os.ReadFile(filepath.Join(root, "terminal-check")); err == nil && string(body) == "local" {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("terminal input did not reach local PTY")
		}
	}
	// The focused terminal consumes component keys before the window shortcut.
	if err := u.KeyDownWithModifiers(f.KeyT, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyT, false)
	frame()
	if u.Focused() != "terminal-screen" {
		t.Fatal("Ctrl+T lost terminal focus")
	}

	// Readline edits and history are handled by bash through the PTY, not a form.
	u.TextInput("printf edit > edit-checX")
	u.KeyDown(f.KeyBackspace, false)
	u.TextInput("k")
	u.KeyDown(f.KeyEnter, false)
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		frame()
		if body, err := os.ReadFile(filepath.Join(root, "edit-check")); err == nil && string(body) == "edit" {
			break
		}
		<-tick.C
	}
	if body, err := os.ReadFile(filepath.Join(root, "edit-check")); err != nil || string(body) != "edit" {
		t.Fatalf("editing did not reach PTY: %q %v", body, err)
	}
	u.KeyDown(f.KeyUp, false)
	u.KeyDown(f.KeyEnter, false)
	frame()
	// Committed multiline input must not submit its second line automatically.
	u.TextInput("printf safe > paste-check\nprintf unsafe > unintended")
	frame()
	if _, err := os.Stat(filepath.Join(root, "unintended")); err == nil {
		t.Fatal("paste submitted another command")
	}
	if err := u.KeyDownWithModifiers(f.KeyC, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyC, false)
	// The terminal driver flushes unread input during SIGINT. Let bash return
	// to readline before simulating the next paste, as a user would.
	for range 5 {
		<-tick.C
		frame()
	}
	u.Clipboard = &testClipboard{text: "printf recovered > interrupt-check"}
	if err := u.KeyDownWithModifiers(f.KeyV, f.Modifiers{Control: true, Shift: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyV, false)
	frame()
	u.KeyDown(f.KeyEnter, false)
	until = time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		frame()
		if body, err := os.ReadFile(filepath.Join(root, "interrupt-check")); err == nil && string(body) == "recovered" {
			return
		}
		<-tick.C
	}
	t.Fatal("interrupt or subsequent command did not reach PTY")
}
