package config_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/config"
)

func TestProfileWorkspaceOverrides(t *testing.T) {
	dir := profileConfigDir(t)
	root := t.TempDir()
	child := filepath.Join(root, "child")
	writeProfile(t, root, `{"global":{"labels":{"command.session.new":"Repository title"}}}`)
	absent, err := config.LoadUserProfile(root)
	if err != nil || len(absent.Labels) != 0 {
		t.Fatalf("workspace file affected profile: %+v, %v", absent, err)
	}
	rootJSON, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	writeProfile(t, dir, fmt.Sprintf(`{
		"global": {
			"labels": {"command.session.new":"Global draft","profile.agent.Code Review":"Reviewer"},
			"order": {"command.session.new":10,"command.inspector.git":0},
			"keybindings": {"session.new":"F8","app.commands":"F9"}
		},
		"workspaces": {%s: {
			"labels": {"command.session.new":"Workspace draft"},
			"order": {"command.session.new":-2},
			"keybindings": {"session.new":""}
		}}
	}`, rootJSON))

	for _, tc := range []struct {
		name, root, title, chord string
		scope                    config.Scope
		rank                     int
	}{
		{name: "exact", root: root, title: "Workspace draft", chord: "", rank: -2, scope: config.ScopeWorkspace},
		{name: "cleaned launch root", root: root + string(filepath.Separator) + ".", title: "Workspace draft", chord: "", rank: -2, scope: config.ScopeWorkspace},
		{name: "not a prefix match", root: child, title: "Global draft", chord: "F8", rank: 10, scope: config.ScopeGlobal},
		{name: "empty launch root", title: "Global draft", chord: "F8", rank: 10, scope: config.ScopeGlobal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := config.LoadUserProfile(tc.root)
			if err != nil {
				t.Fatal(err)
			}
			if p.Scope != tc.scope || !maps.Equal(p.Labels, map[string]string{"command.session.new": tc.title, "profile.agent.Code Review": "Reviewer"}) ||
				!maps.Equal(p.Order, map[string]int{"command.session.new": tc.rank, "command.inspector.git": 0}) ||
				!maps.Equal(p.Keybindings, map[string]string{"session.new": tc.chord, "app.commands": "F9"}) {
				t.Fatalf("LoadUserProfile(%q) = %+v, want scope=%q title=%q rank=%d chord=%q", tc.root, p, tc.scope, tc.title, tc.rank, tc.chord)
			}
		})
	}
}

func TestProfileRejectsInvalidData(t *testing.T) {
	dir := profileConfigDir(t)
	for _, tc := range []struct {
		name, data string
	}{
		{name: "wrong top-level type", data: `null`},
		{name: "trailing JSON", data: `{} {}`},
		{name: "duplicate fields", data: `{"global":{},"global":{}}`},
		{name: "duplicate IDs", data: `{"global":{"labels":{"command.app.commands":"A","command.app.commands":"B"}}}`},
		{name: "unknown executable field", data: `{"global":{"run":"echo bad"}}`},
		{name: "relative workspace root", data: `{"workspaces":{"project":{}}}`},
		{name: "null section", data: `{"global":{"order":null}}`},
		{name: "null shortcut not unbinding", data: `{"global":{"keybindings":{"app.commands":null}}}`},
		{name: "blank label", data: `{"global":{"labels":{"command.app.commands":" "}}}`},
		{name: "invalid label text", data: `{"global":{"labels":{"command.app.commands":"line\nlabel"}}}`},
		{name: "invalid ID", data: `{"global":{"labels":{"../file":"Rename"}}}`},
		{name: "fractional order", data: `{"global":{"order":{"command.app.commands":1.5}}}`},
		{name: "oversized order", data: `{"global":{"order":{"command.app.commands":1000001}}}`},
		{name: "oversized file", data: `{}` + strings.Repeat(" ", 64<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeProfile(t, dir, tc.data)
			p, err := config.LoadUserProfile(t.TempDir())
			if !errors.Is(err, config.ErrInvalidProfile) {
				t.Fatalf("LoadUserProfile: error = %v, want %v", err, config.ErrInvalidProfile)
			}
			if p.Scope != "" || len(p.Labels)+len(p.Order)+len(p.Keybindings) != 0 {
				t.Fatalf("invalid config returned partial data: %+v", p)
			}
		})
	}
}

func TestProfileRejectsSymlinks(t *testing.T) {
	for _, name := range []string{"file", "desktop directory"} {
		t.Run(name, func(t *testing.T) {
			dir := profileConfigDir(t)
			targetDir := t.TempDir()
			writeProfile(t, targetDir, `{"global":{"labels":{"command.session.new":"Linked profile"}}}`)
			target, link := targetDir, dir
			if name == "file" {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(targetDir, "profile.json")
				link = filepath.Join(dir, "profile.json")
			}
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				if errors.Is(err, os.ErrPermission) {
					t.Skipf("symlink creation not permitted: %v", err)
				}
				t.Fatal(err)
			}
			if _, err := config.LoadUserProfile(targetDir); !errors.Is(err, config.ErrInvalidProfile) {
				t.Fatalf("symlink %s: error = %v, want %v", name, err, config.ErrInvalidProfile)
			}
		})
	}
}

func TestProfileOrderRanksBeforeUnranked(t *testing.T) {
	profile := config.Profile{Order: map[string]int{"one": 99, "two": 0, "three": 0, "four": -2}}
	ids := []string{"unranked.z", "one", "two", "unranked.a", "three", "four"}
	slices.SortStableFunc(ids, profile.CompareOrder)
	if want := []string{"four", "two", "three", "one", "unranked.z", "unranked.a"}; !slices.Equal(ids, want) {
		t.Fatalf("sorted IDs = %v, want %v", ids, want)
	}
}

func profileConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	userDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(userDir, "zarlcode-desktop")
}

func writeProfile(t *testing.T, dir, data string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "profile.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
