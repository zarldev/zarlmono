package preferences_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/preferences"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestEditorScopedRoute(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc := prefs.NewService(store, nil, root)
	if err := svc.SetModelSelection(ctx, prefs.ScopeGlobal, prefs.ModelSelection{Provider: "openai", Model: "global-model"}); err != nil {
		t.Fatal(err)
	}
	checkTarget := func(want string) {
		t.Helper()
		got, err := session.NextModel(ctx, store, root)
		if err != nil || got != want {
			t.Fatalf("route = %q, %v; want %q", got, err, want)
		}
	}
	checkTarget("openai-codex / gpt-6-luna")
	e, err := preferences.Open(ctx, store, root)
	if err != nil {
		t.Fatal(err)
	}
	if got, source := e.Value(e.Lookup(prefs.KeyModel)); got != "global-model" || source != "global" {
		t.Fatalf("inherited %q (%s)", got, source)
	}
	e.Set(prefs.KeyProvider, "ollama")
	e.Set(prefs.KeyModel, "local-model")
	e.Set(prefs.KeyMaxIterations, "invalid")
	if err := e.Apply(ctx); err == nil || !strings.Contains(err.Error(), "max iterations") {
		t.Fatalf("validation = %v", err)
	}
	if _, err := svc.GetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyProvider); !errors.Is(err, prefs.ErrNotFound) {
		t.Fatalf("partial save: %v", err)
	}
	e.Set(prefs.KeyMaxIterations, "33")
	if err := e.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	checkTarget("ollama / local-model")
	e, err = preferences.Open(ctx, store, root)
	if err != nil {
		t.Fatal(err)
	}
	if got, source := e.Value(e.Lookup(prefs.KeyModel)); got != "local-model" || source != "workspace" {
		t.Fatalf("restored %q (%s)", got, source)
	}
	e.Reset(prefs.KeyProvider)
	if err := e.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	checkTarget("openai / global-model")
	e.Set(prefs.KeySandbox, "off")
	if err := e.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if value, err := svc.GetSetting(ctx, prefs.ScopeWorkspace, prefs.KeySandbox); err != nil || value.Value != "off" {
		t.Fatalf("shared sandbox edit = %v %v", value, err)
	}
	e.Reset(prefs.KeySandbox)
	e.Set(prefs.KeyCredentialProtection, prefs.CredentialProtectionOff)
	if err := e.Apply(ctx); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("ordinary protection change: %v", err)
	}
	if value, err := svc.GetSetting(ctx, prefs.ScopeWorkspace, prefs.KeySandbox); err != nil || value.Value != "off" {
		t.Fatal("rejected batch was partially saved")
	}
	e.Discard()
	e.Scope = prefs.ScopeGlobal
	e.Reset(prefs.KeyCredentialProtection)
	if err := e.Apply(ctx); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("ordinary protection reset: %v", err)
	}
	e.Discard()
	e.Scope = prefs.ScopeWorkspace
	e.Set(preferences.FollowTarget, "off")
	if err := e.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	checkTarget("openai-codex / gpt-6-luna")
}
