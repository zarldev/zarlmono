package ui_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

func TestProfilePaletteKeepsWorkspaceOverridesWindowLocal(t *testing.T) {
	dir := filepath.Join(isolateCommandConfig(t), "zarlcode-desktop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keybindings.json"), []byte(`{"app.commands":"F8","inspector.git":"F7"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	rootJSON, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{
		"global": {
			"labels": {"command.inspector.git":"Global history"},
			"order": {"command.inspector.git":-5},
			"keybindings": {"app.commands":"F9","session.new":"F11"}
		},
		"workspaces": {%s: {
			"labels": {"command.inspector.git":"Workspace history","command.session.new":"Workspace draft"},
			"order": {"command.session.new":-8},
			"keybindings": {"app.commands":"F10","session.new":"F12"}
		}}
	}`, rootJSON)
	if err := os.WriteFile(filepath.Join(dir, "profile.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	plat, err := platform.New()
	if err != nil {
		t.Fatal(err)
	}
	plat.Config.Labels["command.session.new"] = "In-memory draft"
	plat.Config.Keybindings["session.new"] = "F6"

	workspace := openScreen(t, session.Launch{Root: root, Platform: plat})
	global := openScreen(t, session.Launch{Root: t.TempDir(), Platform: plat})
	for _, tc := range []struct {
		name, first, history string
		s                    *screen
		open, shadowed       f.Key
	}{
		{name: "workspace", first: "command:session.new", history: "Workspace history", s: workspace, open: f.KeyF10, shadowed: f.KeyF9},
		{name: "global", first: "command:inspector.git", history: "Global history", s: global, open: f.KeyF9, shadowed: f.KeyF8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := tc.s.v.UI
			pressCommandKey(t, tc.s, tc.shadowed, f.Modifiers{})
			if u.Visible("palette") {
				t.Fatalf("shadowed shortcut %q opened the palette", tc.shadowed)
			}
			pressCommandKey(t, tc.s, tc.open, f.Modifiers{})
			if !u.Visible("palette") {
				t.Fatalf("effective shortcut %q did not open the palette", tc.open)
			}
			state, err := u.CommandState("actions")
			if err != nil {
				t.Fatal(err)
			}
			if len(state.VisibleIDs) == 0 || state.VisibleIDs[0] != tc.first {
				t.Fatalf("palette order = %v, want %s first", state.VisibleIDs, tc.first)
			}
			for _, row := range []struct{ title, shortcut string }{{tc.history, "F7"}, {"In-memory draft", "F6"}} {
				if err := u.SetCommandQuery("actions", row.title); err != nil {
					t.Fatal(err)
				}
				tc.s.frames(2)
				if !slices.ContainsFunc(u.AccessibilityTree(), func(node f.AccessibilityNode) bool {
					return node.Name == row.title && node.Description == row.shortcut
				}) {
					t.Errorf("palette missing label %q with shortcut %q", row.title, row.shortcut)
				}
			}
		})
	}
	if len(plat.Config.Labels) != 1 || len(plat.Config.Order) != 0 || len(plat.Config.Keybindings) != 1 || len(plat.Commands.Snapshot()) != 0 {
		t.Fatal("initializing the windows modified the source platform")
	}
}
