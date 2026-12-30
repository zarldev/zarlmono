package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskReviewAndHandoff(t *testing.T) {
	dir := filepath.Join(isolateCommandConfig(t), "zarlcode-desktop")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "panels.json"), []byte(`{"sources":"read"}`), 0600); err != nil {
		t.Fatal(err)
	}
	launch := sessionLaunch(t, &batchFixture{})
	launch.Platform = desktopPlatform(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Dir(dir))
	if err := os.WriteFile(filepath.Join(launch.Root, "Alpha.txt"), []byte("first child result"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("skip")
	send := func(text string) {
		t.Helper()
		s.click("draft")
		s.v.UI.TextInput(text)
		s.frames(2)
		s.click("send")
		s.wait()
	}
	send("check a pair of files")
	send("/panel.sources")
	if got := s.text("inspect-heading"); got != "sources · 2" {
		t.Fatalf("panel count: %s, %s", got, s.accessible())
	}
	s.click("review-failures")
	if got := s.text("inspect-heading"); got != "Failures · 1" {
		t.Fatalf("failed call filter: %s", s.accessible())
	}
	clickNamedRow(t, s, "↗ Inspect #3")
	if !strings.Contains(s.text("inspect-heading"), "failed") {
		t.Fatal("missing failure detail", s.accessible())
	}
	s.click("inspect-agents")
	s.click("agent-compare")
	send("check another file")
	if got := s.accessible(); !strings.Contains(got, "Baseline") || !strings.Contains(got, "Selected") {
		t.Fatalf("missing run comparison: %s", got)
	}
	s.click("draft")
	s.v.UI.TextInput("retain my draft")
	s.frames(2)
	s.click("agent-handoff")
	if got := s.text("draft"); !strings.HasPrefix(got, "retain my draft\n\nContinue from this run") || strings.Contains(got, "first child result") || s.text("state") != "ready" {
		t.Fatalf("handoff replaced draft, exposed output or sent a turn: %q", got)
	}
}

func TestProfileDiscoveryDraft(t *testing.T) {
	isolateCommandConfig(t)
	launch := sessionLaunch(t, &batchFixture{})
	dir := filepath.Join(launch.Root, ".zarlcode", "skills", "check-source")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: check-source\ndescription: Inspect source files\n---\nprivate instructions\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("/skills")
	s.frames(2)
	s.click("send")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "Inspect source files") || strings.Contains(got, "private instructions") {
		t.Fatalf("profile metadata: %s", got)
	}
	s.click("catalog-insert")
	if got := s.text("draft"); !strings.Contains(got, `skill named "check-source"`) || strings.Contains(got, "private instructions") || s.text("state") != "ready" {
		t.Fatalf("unsafe profile insertion: %s", got)
	}
}
