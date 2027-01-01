package extensions_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/extensions"
)

const validManifest = `{"version":1,"name":"sample","enabled":true,"prompts":[{"slug":"draft","text":"hello"}]}`

func TestLoadContributions(t *testing.T) {
	dir := makeExtensionsDir(t, setUserConfig(t))
	writeFile(t, dir, "review.json", `{
		"version": 1, "name": "review-kit", "enabled": true,
		"prompts": [{"slug": "draft", "text": "  Literal ${HOME} {{name}}\n/quit  "}],
		"panels": [{"slug": "changes", "tools": ["apply_patch", "MCP.server-tool"]}]
	}`)
	writeFile(t, dir, "sample.json", validManifest)
	writeFile(t, dir, "disabled.json", `{"version":1,"name":"disabled","enabled":false,"prompts":[{"slug":"draft","text":"disabled"}]}`)
	writeFile(t, dir, "omitted.json", `{"version":1,"name":"omitted","panels":[{"slug":"changes","tools":["bash"]}]}`)
	writeFile(t, dir, "notes.txt", "not a manifest")

	got, err := extensions.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	wantPrompts := map[string]string{"review-kit.draft": "  Literal ${HOME} {{name}}\n/quit  ", "sample.draft": "hello"}
	wantPanels := map[string][]string{"review-kit.changes": {"apply_patch", "MCP.server-tool"}}
	if !maps.Equal(got.Prompts, wantPrompts) || !maps.EqualFunc(got.Panels, wantPanels, slices.Equal[[]string]) {
		t.Fatalf("Load() = %+v, want prompts %v and panels %v", got, wantPrompts, wantPanels)
	}
}

func TestLoadIgnoresWorkspaceAndDoesNotCreateConfig(t *testing.T) {
	configDir := setUserConfig(t)
	workspace := t.TempDir()
	t.Chdir(workspace)
	writeFile(t, makeExtensionsDir(t, workspace), "workspace.json", validManifest)

	got, err := extensions.Load()
	if err != nil || len(got.Prompts) != 0 || len(got.Panels) != 0 {
		t.Fatalf("Load() with only workspace manifests = %+v, %v; want no contributions", got, err)
	}
	if _, err := os.Lstat(filepath.Join(configDir, "zarlcode-desktop")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("desktop config created by Load(): stat error = %v, want %v", err, os.ErrNotExist)
	}
}

func TestLoadRejectsInvalidManifestsWithoutPartialResults(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		problem string
	}{
		{name: "unknown version", input: `{"version":2,"name":"bad","enabled":true}`, problem: "expected manifest version 1"},
		{name: "invalid name", input: `{"version":1,"name":"sub.path","enabled":true}`, problem: "extension name must be a lowercase slug"},
		{name: "duplicate extension", input: `{"version":1,"name":"sample"}`, problem: "duplicate extension name"},
		{name: "duplicate JSON key", input: `{"version":1,"name":"other","enabled":false,"enabled":true}`, problem: "duplicate object member name"},
		{name: "case variant", input: `{"version":1,"name":"other","Enabled":true}`, problem: "unknown object member name"},
		{name: "permissions", input: `{"version":1,"name":"other","permissions":[]}`, problem: "unknown object member name"},
		{name: "execution", input: `{"version":1,"name":"other","execution":null}`, problem: "unknown object member name"},
		{name: "nested command", input: `{"version":1,"name":"other","prompts":[{"slug":"draft","text":"hello","command":"echo hi"}]}`, problem: "unknown object member name"},
		{name: "nested panel pattern", input: `{"version":1,"name":"other","panels":[{"slug":"review","tools":["bash"],"pattern":".*"}]}`, problem: "unknown object member name"},
		{name: "not boolean", input: `{"version":1,"name":"other","enabled":"true"}`, problem: "parse manifest"},
		{name: "trailing object", input: `{"version":1,"name":"other"} {}`, problem: "parse manifest"},
		{name: "invalid prompt slug", input: `{"version":1,"name":"other","prompts":[{"slug":"../draft","text":"hello"}]}`, problem: "prompt identifier must be a lowercase slug"},
		{name: "blank prompt", input: `{"version":1,"name":"other","prompts":[{"slug":"draft","text":" \n"}]}`, problem: "must contain nonblank text"},
		{name: "duplicate prompts", input: `{"version":1,"name":"other","prompts":[{"slug":"draft","text":"first"},{"slug":"draft","text":"second"}]}`, problem: "duplicate contribution slug"},
		{name: "duplicate panels", input: `{"version":1,"name":"other","panels":[{"slug":"review","tools":["bash"]},{"slug":"review","tools":["grep"]}]}`, problem: "duplicate contribution slug"},
		{name: "duplicate across types", input: `{"version":1,"name":"other","prompts":[{"slug":"draft","text":"hello"}],"panels":[{"slug":"draft","tools":["bash"]}]}`, problem: "duplicate contribution slug"},
		{name: "empty tool set", input: `{"version":1,"name":"other","panels":[{"slug":"review","tools":[]}]}`, problem: "must list 1–32 tool names"},
		{name: "tool glob", input: `{"version":1,"name":"other","panels":[{"slug":"review","tools":["bash*"]}]}`, problem: "must use exact tool names"},
		{name: "duplicate tools", input: `{"version":1,"name":"other","panels":[{"slug":"review","tools":["bash","bash"]}]}`, problem: "duplicate tool name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := makeExtensionsDir(t, setUserConfig(t))
			writeFile(t, dir, "a.json", validManifest)
			writeFile(t, dir, "z.json", tc.input)
			requireInvalid(t, `extension manifest "z.json"`, tc.problem)
		})
	}
}

func TestLoadBoundsDiscovery(t *testing.T) {
	t.Run("bytes", func(t *testing.T) {
		dir := makeExtensionsDir(t, setUserConfig(t))
		const limit = 16 << 10
		lastByte := validManifest + strings.Repeat(" ", limit-len(validManifest))
		writeFile(t, dir, "sample.json", lastByte)
		got, err := extensions.Load()
		if err != nil || got.Prompts["sample.draft"] != "hello" {
			t.Fatalf("Load() at byte limit = %+v, %v", got, err)
		}
		writeFile(t, dir, "sample.json", lastByte+" ")
		requireInvalid(t, "manifest exceeds 16384 bytes")
	})
	t.Run("manifest count", func(t *testing.T) {
		dir := makeExtensionsDir(t, setUserConfig(t))
		for i := range 32 {
			writeFile(t, dir, fmt.Sprintf("%d.json", i), fmt.Sprintf(`{"version":1,"name":"ext-%d"}`, i))
		}
		if _, err := extensions.Load(); err != nil {
			t.Fatalf("Load() at manifest limit: %v", err)
		}
		writeFile(t, dir, "extra.json", `{"version":1,"name":"extra"}`)
		requireInvalid(t, "directory exceeds 32 manifests")
	})
	t.Run("directory entries", func(t *testing.T) {
		dir := makeExtensionsDir(t, setUserConfig(t))
		for i := range 128 {
			writeFile(t, dir, fmt.Sprintf("%d.txt", i), "ignored")
		}
		if _, err := extensions.Load(); err != nil {
			t.Fatalf("Load() at directory entry limit: %v", err)
		}
		writeFile(t, dir, "extra.txt", "ignored")
		requireInvalid(t, "directory exceeds 128 entries")
	})
}

func TestLoadRejectsSymlinks(t *testing.T) {
	t.Run("desktop directory", func(t *testing.T) {
		base := setUserConfig(t)
		target := filepath.Join(base, "target")
		writeFile(t, makeExtensionsDir(t, base), "sample.json", validManifest)
		if err := os.Rename(filepath.Join(base, "zarlcode-desktop"), target); err != nil {
			t.Fatal(err)
		}
		linkTo(t, target, filepath.Join(base, "zarlcode-desktop"))
		requireInvalid(t, "open desktop config directory")
	})
	t.Run("extensions directory", func(t *testing.T) {
		base := setUserConfig(t)
		target := makeExtensionsDir(t, t.TempDir())
		writeFile(t, target, "sample.json", validManifest)
		if err := os.MkdirAll(filepath.Join(base, "zarlcode-desktop"), 0o700); err != nil {
			t.Fatal(err)
		}
		linkTo(t, target, filepath.Join(base, "zarlcode-desktop", "extensions"))
		requireInvalid(t, "open extensions directory")
	})
	t.Run("manifest file", func(t *testing.T) {
		dir := makeExtensionsDir(t, setUserConfig(t))
		writeFile(t, dir, "data.txt", validManifest)
		linkTo(t, filepath.Join(dir, "data.txt"), filepath.Join(dir, "sample.json"))
		requireInvalid(t, `extension manifest "sample.json"`)
	})
}

func TestLoadRejectsDirectoryNamedAsManifest(t *testing.T) {
	dir := makeExtensionsDir(t, setUserConfig(t))
	if err := os.Mkdir(filepath.Join(dir, "sample.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	requireInvalid(t, `extension manifest "sample.json"`)
}

func setUserConfig(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("HOME", base)
	t.Setenv("AppData", base)
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("user config directory %q not isolated in %q: %v", dir, base, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func makeExtensionsDir(t *testing.T, base string) string {
	t.Helper()
	dir := filepath.Join(base, "zarlcode-desktop", "extensions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func linkTo(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if errors.Is(err, os.ErrPermission) || errors.Is(err, errors.ErrUnsupported) {
			t.Skipf("cannot create symlink: %v", err)
		}
		t.Fatal(err)
	}
}

func requireInvalid(t *testing.T, diagnostics ...string) {
	t.Helper()
	got, err := extensions.Load()
	if !errors.Is(err, extensions.ErrInvalid) {
		t.Fatalf("Load() error = %v; want ErrInvalid", err)
	}
	for _, text := range diagnostics {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("Load() error = %q; want diagnostic %q", err, text)
		}
	}
	if got.Prompts != nil || got.Panels != nil {
		t.Errorf("Load() returned partial contributions: %+v", got)
	}
}
