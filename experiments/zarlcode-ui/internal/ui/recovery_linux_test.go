//go:build linux

package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/recovery"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestWindowRecovery(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	model := sessionModel{inputs: make(chan []llm.Message, 8)}
	launch := sessionLaunch(t, model)
	var inspectorWidth float64
	t.Run("enable then close", func(t *testing.T) {
		s := openScreen(t, launch)
		s.click("window-recovery")
		s.click("recovery-cancel")
		if recovery.Exists(config, launch.Root) {
			t.Fatal("recovery activated without consent")
		}
		s.click("window-recovery")
		s.click("recovery-confirm")
		if !recovery.Exists(config, launch.Root) {
			t.Fatal("no opt-in snapshot", s.accessible())
		}
		s.click("skip")
		s.click("draft")
		s.v.UI.TextInput("Saved work")
		s.frames(2)
		s.click("send")
		s.wait()
		s.click("draft")
		s.v.UI.TextInput("Unsent · α")
		s.frames(2)
		s.click("new")
		s.click("draft")
		s.v.UI.TextInput("Second draft")
		s.frames(2)
		s.click("reorder-sessions")
		pressCommandKey(t, s, f.KeyUp, f.Modifiers{})
		pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
		pressCommandKey(t, s, f.KeyPeriod, f.Modifiers{Control: true})
		if !s.v.UI.FocusWidget("inspector-divider") {
			t.Fatal("inspector divider missing")
		}
		pressCommandKey(t, s, f.KeyLeft, f.Modifiers{})
		s.wait()
		inspectorWidth = resizeBounds(t, s.v.UI, "inspector").W
		other := openScreen(t, launch)
		if !strings.Contains(other.text("start-status"), "another window") {
			t.Fatal("a second window should not claim recovery", other.accessible())
		}
		s.click("draft")
		s.v.UI.TextInput("!")
		s.frames(1) // Close before the next debounced save.
	})
	t.Run("restore without resubmitting", func(t *testing.T) {
		s := openScreen(t, launch)
		s.wait()
		if s.text("session-count") != "02" || s.text("title") != "Saved work" || !strings.Contains(s.text("draft"), "Unsent · α") || !strings.Contains(s.text("draft"), "!") || !strings.Contains(s.accessible(), "Summary") {
			t.Fatal("active session not restored", s.accessible())
		}
		assertResizeWidth(t, s.v.UI, "inspector", inspectorWidth)
		pressCommandKey(t, s, f.KeyPeriod, f.Modifiers{Control: true})
		if s.text("draft") != "Second draft" || len(model.inputs) != 1 {
			t.Fatalf("got draft %q, model calls %d", s.text("draft"), len(model.inputs))
		}
		// The second draft was moved to the top before closing the window.
		s.click("sessions")
		if s.text("draft") != "Second draft" {
			t.Fatal("restored sidebar lost the reordered tabs", s.accessible())
		}
		s.click("home")
		s.click("window-recovery")
		s.click("recovery-confirm")
	})
	if recovery.Exists(config, launch.Root) {
		t.Fatal("turning off recovery left private text on disk")
	}
}

func TestUnavailableRecovery(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	launch := sessionLaunch(t, sessionModel{inputs: make(chan []llm.Message, 1)})
	store, err := recovery.Open(config, launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	err = store.Save(recovery.State{Tabs: []recovery.Tab{{ID: "missing", Draft: "Unsent"}, {Draft: "Other"}}})
	store.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("missing record", func(t *testing.T) {
		s := openScreen(t, launch)
		s.wait()
		if !strings.Contains(s.text("title"), "unavailable") || s.text("draft") != "Unsent" || s.text("session-count") != "02" {
			t.Fatal("missing history swallowed drafts", s.accessible())
		}
	})
	files, err := filepath.Glob(filepath.Join(config, "zarlcode-desktop", "recovery", "*", "window.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("recovery files: %v, %v", files, err)
	}
	if err := os.WriteFile(files[0], []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("corrupt snapshot", func(t *testing.T) {
		s := openScreen(t, launch)
		if !strings.Contains(s.text("start-status"), "unreadable") || s.text("draft") != "" {
			t.Fatal("expected a safe empty session and an explanation", s.accessible())
		}
	})
	if data, err := os.ReadFile(files[0]); err != nil || string(data) != "broken" {
		t.Fatalf("damaged file overwritten: %q %v", data, err)
	}
}
