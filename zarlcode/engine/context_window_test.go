package engine_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/oauth/codex"
	"github.com/zarldev/zarlmono/zkit/vault"
)

func TestLiveRunnerContextWindow(t *testing.T) {
	t.Parallel()

	workspace, err := code.NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatalf("workspace: %v", err)
	}
	live := engine.NewLiveRunner(nil, workspace, "model")
	if got := live.RunTarget().Window; got != engine.LiveContextWindow {
		t.Fatalf("default context window = %d, want %d", got, engine.LiveContextWindow)
	}

	live.SetContextWindow(131_072)
	if got := live.RunTarget().Window; got != 131_072 {
		t.Fatalf("context window = %d, want 131072", got)
	}

	live.SetContextWindow(0)
	live.SetContextWindow(-1)
	if got := live.RunTarget().Window; got != 131_072 {
		t.Fatalf("context window after non-positive updates = %d, want 131072", got)
	}
}

func TestValidateCodexModelKeepsAstraPreset(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	store, err := db.Open(ctx, filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	v, err := vault.Open(root, func(bool, bool) (string, error) { return "test-passphrase", nil })
	if err != nil {
		t.Fatal(err)
	}
	settings := engine.NewSettings(store, v, nil, root)
	const cred = `{"access":"test","account_id":"test","expires_unix":4102444800}`
	if err := settings.Svc.SetKey(ctx, prefs.ScopeGlobal, codex.CredProvider, cred); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"models":[{"slug":"gpt-5.5"},{"slug":"gpt-6.2-astra"}]}`)
	}))
	t.Cleanup(srv.Close)
	spec := engine.ProviderSpec{Name: codex.CredProvider, Model: "gpt-6.2-astra-high", BaseURL: srv.URL}
	got, changed, err := settings.ValidateCodexModel(ctx, spec)
	if err != nil || changed || got.Model != spec.Model {
		t.Fatalf("validated model = %q, changed = %v, err = %v", got.Model, changed, err)
	}
	// A later picker selection may already have committed by the time discovery finishes.
	manual := prefs.ModelSelection{Provider: "local", Model: "manual"}
	if err := settings.Svc.SetModelSelection(ctx, prefs.ScopeWorkspace, manual); err != nil {
		t.Fatal(err)
	}
	spec.Model = "unavailable"
	got, changed, err = settings.ValidateCodexModel(ctx, spec)
	if err != nil || !changed || got.Model == spec.Model {
		t.Fatalf("fallback = %q, changed = %v, err = %v", got.Model, changed, err)
	}
	saved, err := settings.Svc.GetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyModel)
	if err != nil || saved.Value != manual.Model {
		t.Fatalf("discovery changed saved model to %q: %v", saved.Value, err)
	}
}
