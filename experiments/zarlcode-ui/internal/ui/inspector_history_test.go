package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestSessionNavigationAndAttention(t *testing.T) {
	launch := sessionLaunch(t, &blockModel{})
	if err := os.WriteFile(filepath.Join(launch.Root, "alpha.txt"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("skip")
	u := s.v.UI
	ctrl := f.Modifiers{Control: true}
	shift := f.Modifiers{Control: true, Shift: true}
	s.click("draft")
	u.TextInput("Find the missing file")
	pressCommandKey(t, s, f.KeyEnter, ctrl)
	s.wait()
	s.click("inspect-plan")
	pressCommandKey(t, s, f.KeyN, ctrl)
	u.TextInput("do not send this")
	s.frames(2)
	if err := u.SetSelection("draft", 11, 4); err != nil {
		t.Fatal(err)
	}
	pressCommandKey(t, s, f.KeyPeriod, shift)
	if s.text("title") != "Find the missing file" || s.text("inspect-heading") != "plan" {
		t.Fatal("previous session did not restore Plan", s.accessible())
	}
	pressCommandKey(t, s, f.KeyPeriod, ctrl)
	if s.text("draft") != "do not send this" {
		t.Fatal("cycling lost draft", s.accessible())
	}
	if anchor, end, ok := u.Selection("draft"); !ok || anchor != 11 || end != 4 {
		t.Fatalf("draft selection = %d:%d, want 11:4", anchor, end)
	}
	pressCommandKey(t, s, f.KeyJ, shift)
	if s.text("title") != "Find the missing file" || !strings.Contains(s.text("inspect-heading"), "failed") || !strings.Contains(s.accessible(), "missing.txt") {
		t.Fatal("attention did not open the failed operation", s.accessible())
	}
	pressCommandKey(t, s, f.KeyB, shift)
	if s.text("inspect-heading") != "plan" {
		t.Fatal("Back did not restore prior inspector", s.accessible())
	}
	pressCommandKey(t, s, f.KeyG, shift)
	if !strings.Contains(s.text("inspect-heading"), "failed") || !u.Visible("inspector-back") {
		t.Fatal("next failure missed the recorded operation", s.accessible())
	}
	s.click("inspector-back")
	if s.text("inspect-heading") != "plan" {
		t.Fatal("Back button and shortcut diverged")
	}
	pressCommandKey(t, s, f.KeyL, ctrl)
	if u.Focused() != "draft" {
		t.Fatalf("composer shortcut focused %q", u.Focused())
	}
	s.click("home")
	s.click("needs-attention")
	if !strings.Contains(s.accessible(), "Find the missing file") {
		t.Fatal("viewing a failure silently resolved it")
	}
}
