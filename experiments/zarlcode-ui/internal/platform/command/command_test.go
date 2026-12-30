package command_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
)

func TestRegistryResolvesByContextAndRejectsAmbiguity(t *testing.T) {
	registry := command.NewRegistry()
	for _, item := range []command.Descriptor{
		{ID: "app.send", Title: "Send", Shortcut: "Ctrl+Enter", Contexts: []string{"global"}},
		{ID: "editor.save", Title: "Save", Shortcut: "Ctrl+S", Contexts: []string{"editor"}},
	} {
		if err := registry.Register(item); err != nil {
			t.Fatal(err)
		}
	}
	if got, ok := registry.Resolve(" ctrl + enter ", "conversation"); !ok || got.ID != "app.send" {
		t.Fatalf("global shortcut resolved to %#v, %t", got, ok)
	}
	if _, ok := registry.Resolve("Ctrl+S", "conversation"); ok {
		t.Fatal("editor shortcut resolved outside its context")
	}
	if err := registry.Register(command.Descriptor{ID: "other.save", Title: "Other Save", Shortcut: "Ctrl+S", Contexts: []string{"editor"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.Resolve("Ctrl+S", "editor"); ok {
		t.Fatal("ambiguous shortcut resolved")
	}
}

func TestConfigureAppliesEffectiveShortcuts(t *testing.T) {
	registry := command.NewRegistry()
	defaults := []command.Descriptor{
		{ID: "app.open", Title: "Open", Shortcut: "Ctrl+O"},
		{ID: "app.new", Title: "New", Shortcut: "Ctrl+N"},
		{ID: "app.other", Title: "Other", Shortcut: "F8"},
	}
	if err := registry.Configure(defaults, map[string]string{
		"app.open": " meta + n ", "app.new": "shift+command+minus", "app.other": "",
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		chord string
		id    command.ID
	}{
		{chord: "Ctrl+N", id: "app.open"},
		{chord: "Ctrl+Shift+-", id: "app.new"},
		{chord: "F8"},
		{chord: "Ctrl+O"},
		{chord: ""},
	} {
		t.Run(tc.chord, func(t *testing.T) {
			got, ok := registry.Resolve(tc.chord, "workbench")
			if got.ID != tc.id || ok != (tc.id != "") {
				t.Fatalf("Resolve(%q) = %q, %t; want %q", tc.chord, got.ID, ok, tc.id)
			}
		})
	}
	if got, ok := registry.Resolve("Meta+Shift+Minus", "workbench"); !ok || got.Shortcut != "Ctrl+Shift+-" {
		t.Fatalf("effective shortcut = %q, %t", got.Shortcut, ok)
	}
}

func TestConfigureRejectsInvalidProfilesAtomically(t *testing.T) {
	for _, tc := range []struct {
		name, id, chord string
		wantErr         error
	}{
		{name: "unknown command", id: "app.missing", chord: "F9", wantErr: command.ErrUnknownCommand},
		{name: "fixed shortcut", id: "app.settings", chord: "", wantErr: command.ErrFixedShortcut},
		{name: "unmodified letter", id: "app.open", chord: "B", wantErr: command.ErrInvalidShortcut},
		{name: "duplicate modifier", id: "app.open", chord: "Ctrl+Meta+J", wantErr: command.ErrInvalidShortcut},
		{name: "effective collision", id: "app.open", chord: "cMd + n", wantErr: command.ErrShortcutConflict},
		{name: "reserved", id: "app.open", chord: "shift+control+v", wantErr: command.ErrShortcutConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := command.NewRegistry()
			old := command.Descriptor{ID: "app.keep", Title: "Keep", Shortcut: "F1"}
			if err := registry.Register(old); err != nil {
				t.Fatal(err)
			}
			err := registry.Configure([]command.Descriptor{
				{ID: "app.open", Title: "Open", Shortcut: "Ctrl+O", Contexts: []string{"global"}},
				{ID: "app.new", Title: "New", Shortcut: "Ctrl+N", Contexts: []string{"workbench"}},
				{ID: "app.settings", Title: "Settings", Shortcut: "Ctrl+,", FixedShortcut: true},
			}, map[string]string{tc.id: tc.chord}, "Ctrl+Shift+V")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Configure(%q: %q) error = %v, want %v", tc.id, tc.chord, err, tc.wantErr)
			}
			if items := registry.Snapshot(); len(items) != 1 || items[0].ID != old.ID || items[0].Shortcut != old.Shortcut {
				t.Fatalf("invalid profile changed registry: %#v", items)
			}
		})
	}
}

func TestLoadUserKeybindings(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("HOME", config)
	t.Setenv("AppData", config)
	userDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(userDir, "zarlcode-desktop")
	path := filepath.Join(dir, "keybindings.json")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := command.LoadUserKeybindings(); err != nil || len(got) != 0 {
		t.Fatalf("missing file: %v, %v", got, err)
	}
	for _, tc := range []struct {
		name, data, diagnostic string
		want                   map[string]string
	}{
		{name: "string map", data: `{"app.open":"F3","app.new":""}`, want: map[string]string{"app.open": "F3", "app.new": ""}},
		{name: "null binding", data: `{"app.open":null}`, diagnostic: "expected a shortcut string"},
		{name: "duplicate keys", data: `{"app.open":"F3","app.open":"F4"}`, diagnostic: "duplicate command"},
		{name: "trailing value", data: `{} []`, diagnostic: "unexpected data"},
		{name: "oversized", data: strings.Repeat(" ", 16<<10) + `{}`, diagnostic: "exceed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := command.LoadUserKeybindings()
			if tc.diagnostic != "" {
				if err == nil || !strings.Contains(err.Error(), tc.diagnostic) || got != nil {
					t.Fatalf("invalid file returned %v, %v; want %q diagnostic", got, err, tc.diagnostic)
				}
				return
			}
			if err != nil || !maps.Equal(got, tc.want) {
				t.Fatalf("LoadUserKeybindings() = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	t.Run("workspace symlink", func(t *testing.T) {
		workspace := filepath.Join(t.TempDir(), "keybindings.json")
		if err := os.WriteFile(workspace, []byte(`{"app.open":"F8"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(workspace, path); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		if got, err := command.LoadUserKeybindings(); err == nil || !strings.Contains(err.Error(), "regular file") || got != nil {
			t.Fatalf("symlink returned %v, %v; want regular-file diagnostic", got, err)
		}
	})
}
