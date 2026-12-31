package ui_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

func TestNavigationDefaultsRespectExistingShortcuts(t *testing.T) {
	isolateCommandConfig(t)
	plat, err := platform.New()
	if err != nil {
		t.Fatal(err)
	}
	plat.Config.Keybindings = map[string]string{"session.new": "Cmd+L", "session.previous": "F6"}
	s := openScreen(t, session.Launch{Root: t.TempDir(), Platform: plat})
	s.click("draft")
	s.v.UI.TextInput("stay local")
	s.frames(2)
	pressCommandKey(t, s, f.KeyL, f.Modifiers{Control: true})
	if s.text("draft") != "" || s.text("session-count") != "02" {
		t.Fatal("new default displaced the existing session.new binding")
	}
	pressCommandKey(t, s, f.KeyF6, f.Modifiers{})
	if got := s.text("draft"); got != "stay local" {
		t.Fatalf("remapped previous session returned to %q", got)
	}
}

func TestCommandRemapsAndPaletteShareActions(t *testing.T) {
	configDir := isolateCommandConfig(t)
	if err := os.MkdirAll(filepath.Join(configDir, "zarlcode-desktop"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "zarlcode-desktop", "keybindings.json"), []byte(`{"app.commands":"F9","session.new":"F8"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	plat, err := platform.New()
	if err != nil {
		t.Fatal(err)
	}
	plat.Config.Keybindings = map[string]string{"session.new": "shift + cmd + n"}
	s := openScreen(t, session.Launch{Root: t.TempDir(), Platform: plat})
	u := s.v.UI
	s.click("draft")
	u.TextInput("unfinished draft")
	s.frames(2)
	pressCommandKey(t, s, f.KeyN, f.Modifiers{Control: true})
	pressCommandKey(t, s, f.KeyF8, f.Modifiers{})
	if got := s.text("draft"); got != "unfinished draft" {
		t.Fatalf("default or shadowed shortcut switched drafts: %q", got)
	}
	pressCommandKey(t, s, f.KeyF9, f.Modifiers{})
	if !u.Visible("palette") || u.Focused() != "actions::input" {
		t.Fatalf("remapped palette not focused: %q", u.Focused())
	}
	state, err := u.CommandState("actions")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"command:inspector.agents", "command:inspector.git", "command:inspector.catalog", "session:0"} {
		if !slices.Contains(state.VisibleIDs, id) {
			t.Errorf("palette missing %q: %v", id, state.VisibleIDs)
		}
	}
	if err := u.SetCommandQuery("actions", "New session"); err != nil {
		t.Fatal(err)
	}
	s.frames(2)
	if !slices.ContainsFunc(u.AccessibilityTree(), func(node f.AccessibilityNode) bool {
		return node.Name == "New session" && node.Description == "Ctrl+Shift+N"
	}) {
		t.Error("palette did not display the effective New session shortcut")
	}
	pressCommandKey(t, s, f.KeyN, f.Modifiers{Meta: true, Shift: true})
	if !u.Visible("palette") {
		t.Fatal("workbench shortcut fired through the palette")
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if u.Visible("palette") || u.Focused() != "draft" || s.text("draft") != "" {
		t.Fatalf("palette action did not focus a new draft: focus=%q draft=%q", u.Focused(), s.text("draft"))
	}
	pressCommandKey(t, s, f.KeyF9, f.Modifiers{})
	if err := u.SetCommandQuery("actions", "01 /"); err != nil {
		t.Fatal(err)
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if got := s.text("draft"); got != "unfinished draft" {
		t.Fatalf("switching back lost draft: %q", got)
	}
	pressCommandKey(t, s, f.KeyN, f.Modifiers{Meta: true, Shift: true})
	if u.Focused() != "draft" || s.text("draft") != "" {
		t.Fatalf("remapped key did not run the same action: focus=%q draft=%q", u.Focused(), s.text("draft"))
	}
}

func TestCommandRejectsConflicts(t *testing.T) {
	isolateCommandConfig(t)
	for _, tc := range []struct {
		name, id, chord string
		wantErr         error
	}{
		{name: "default", id: "session.new", chord: "Meta+K", wantErr: command.ErrShortcutConflict},
		{name: "copy", id: "session.new", chord: "Control+C", wantErr: command.ErrShortcutConflict},
		{name: "terminal", id: "session.new", chord: "Ctrl+Shift+T", wantErr: command.ErrShortcutConflict},
		{name: "submit", id: "session.new", chord: "Ctrl+Enter", wantErr: command.ErrShortcutConflict},
		{name: "settings", id: "app.settings", chord: "F10", wantErr: command.ErrFixedShortcut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plat, err := platform.New()
			if err != nil {
				t.Fatal(err)
			}
			plat.Config.Keybindings = map[string]string{tc.id: tc.chord}
			view, err := ui.NewSessions(session.Launch{Root: t.TempDir(), Platform: plat}, "fixture", "")
			if err == nil {
				view.Close()
				view.UI.Close()
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("NewSessions(%q: %q) error = %v, want %v", tc.id, tc.chord, err, tc.wantErr)
			}
		})
	}
}

func TestUserPromptIsDraftOnly(t *testing.T) {
	dir := filepath.Join(isolateCommandConfig(t), "zarlcode-desktop")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prompts.json"), []byte(`{"review":"Review this change"}`), 0600); err != nil {
		t.Fatal(err)
	}
	plat, err := platform.New()
	if err != nil {
		t.Fatal(err)
	}
	plat.Config.Keybindings["prompt.review"] = "F8"
	s := openScreen(t, session.Launch{Root: t.TempDir(), Platform: plat})
	s.click("draft")
	s.v.UI.TextInput("/prompt.review")
	s.frames(2)
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
	if got := s.text("draft"); got != "Review this change" {
		t.Fatalf("slash template: %q", got)
	}
	pressCommandKey(t, s, f.KeyF8, f.Modifiers{})
	if got := s.text("draft"); got != "Review this change\n\nReview this change" || s.text("state") != "ready" {
		t.Fatalf("shortcut replaced or sent the draft: %q", got)
	}
}

func isolateCommandConfig(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("AppData", root)
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func pressCommandKey(t *testing.T, s *screen, key f.Key, mods f.Modifiers) {
	t.Helper()
	if err := s.v.UI.KeyDownWithModifiers(key, mods); err != nil {
		t.Fatal(err)
	}
	s.v.UI.KeyUpWithModifiers(key, mods)
	s.frames(3)
}

func TestComposerLocalCommands(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	submit := func(text string) {
		t.Helper()
		s.click("draft")
		s.v.UI.TextInput(text)
		s.frames(2)
		pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
		if s.text("draft") != "" || s.text("state") != "ready" {
			t.Fatalf("%s entered the runner or stayed in draft", text)
		}
	}
	submit("/agents")
	if !s.v.UI.Visible("inspect-body") || s.text("inspect-heading") != "Agent runs · 0" || !strings.Contains(s.accessible(), "No live agent") {
		t.Fatal("/agents did not open the empty Agents pane", s.accessible())
	}
	submit("/help")
	state, err := s.v.UI.CommandState("actions")
	if err != nil {
		t.Fatal(err)
	}
	if !s.v.UI.Visible("palette") || !slices.Contains(state.VisibleIDs, "command:inspector.git") || slices.Contains(state.VisibleIDs, "session:0") {
		t.Fatalf("slash discovery: %v", state.VisibleIDs)
	}
}
