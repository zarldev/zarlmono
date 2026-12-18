package tui_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
)

func TestLiteLLMGatewayEditor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	root := t.TempDir()
	open := func(workspace string) *engine.Settings {
		t.Helper()
		s, err := engine.OpenSettings(ctx, workspace, func(bool, bool) (string, error) { return "test-passphrase", nil })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/v1/models" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected gateway request: %s", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"data":[{"id":"my-alias"}]}`)
	}))
	t.Cleanup(gateway.Close)
	s := open(root)
	if err := s.SetupCredentialVault(ctx, "test-passphrase"); err != nil {
		t.Fatal(err)
	}
	if err := s.Svc.SetKey(ctx, prefs.ScopeGlobal, "litellm", "test-key"); err != nil {
		t.Fatal(err)
	}
	ui := tui.New()
	ui.SetSettings(s)
	ui.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	openSettings(t, ui)
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	for _, def := range s.Registry.All() {
		if def.Name == "litellm" {
			break
		}
		ui.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	edit := func() {
		t.Helper()
		ui.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
		if view := ansi.Strip(ui.View().Content); !strings.Contains(view, "LiteLLM gateway root") {
			t.Fatalf("missing gateway editor:\n%s", view)
		}
		ui.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	}
	edit()
	ui.Update(tea.PasteMsg{Content: "https://cancel.example"})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if got, err := s.Svc.LiteLLMBaseURL(ctx); err != nil || got != "" {
		t.Fatalf("cancel changed endpoint: %q, %v", got, err)
	}
	edit()
	ui.Update(tea.PasteMsg{Content: gateway.URL + "/proxy/v1/"})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got, err := s.Svc.LiteLLMBaseURL(ctx); err != nil || got != gateway.URL+"/proxy" {
		t.Fatalf("saved endpoint = %q, %v", got, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := open(root)
	def, err := restarted.Registry.Parse("litellm")
	if err != nil || !def.Builtin || def.AdapterType != backends.AdapterTypes.LITELLM || def.BaseURL != gateway.URL+"/proxy" {
		t.Fatalf("restarted provider = %+v, %v", def, err)
	}
	models, err := restarted.Registry.FetchModels(ctx, "litellm")
	if err != nil || !slices.Equal(models, []string{"my-alias"}) {
		t.Fatalf("models = %v, %v", models, err)
	}
	other, err := open(t.TempDir()).Registry.Parse("litellm")
	if err != nil || other.BaseURL != "http://localhost:4000" {
		t.Fatalf("other workspace = %+v, %v", other, err)
	}
}

func TestLiteLLMInvalidGatewayRecovery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx, root := t.Context(), t.TempDir()
	open := func() *engine.Settings {
		t.Helper()
		s, err := engine.OpenInteractiveSettings(ctx, root, func(bool, bool) (string, error) { return "test-passphrase", nil })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	seed := open()
	if err := seed.SetupCredentialVault(ctx, "test-passphrase"); err != nil {
		t.Fatal(err)
	}
	if err := seed.Svc.SetKey(ctx, prefs.ScopeGlobal, "litellm", "test-key"); err != nil {
		t.Fatal(err)
	}
	const rejected = "https://example.invalid/?token=secret-canary"
	if err := seed.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyLiteLLMBaseURL, rejected); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	s := open()
	if _, err := s.Registry.Parse("openai"); err != nil {
		t.Fatalf("unrelated provider unavailable: %v", err)
	}
	if _, err := s.Registry.FetchModels(ctx, "litellm"); !errors.Is(err, backends.ErrProviderDisabled) {
		t.Fatalf("model discovery not disabled: %v", err)
	}
	prov, _, err := s.BuildActive(ctx, engine.ProviderSpec{Name: "litellm", Model: "test"})
	if prov != nil || !errors.Is(err, backends.ErrProviderDisabled) || strings.Contains(err.Error(), "secret-canary") {
		t.Fatalf("expected disabled provider with safe error, got %v", err)
	}
	ui := tui.New()
	ui.SetSettings(s)
	ui.SetOnboarding(err.Error(), true)
	ui.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	openSettings(t, ui)
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	for _, def := range s.Registry.All() {
		if def.Name == "litellm" {
			break
		}
		ui.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	ui.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	view := ansi.Strip(ui.View().Content)
	if !strings.Contains(view, "LiteLLM gateway root") || strings.Contains(view, "secret-canary") {
		t.Fatal("expected a redacted gateway repair editor")
	}
	const replacement = "https://trusted.example/proxy"
	ui.Update(tea.PasteMsg{Content: replacement})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, err := s.Registry.Parse("litellm"); !errors.Is(err, backends.ErrProviderDisabled) {
		t.Fatal("repair re-enabled the provider before restart")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := open()
	if def, err := restarted.Registry.Parse("litellm"); err != nil || def.BaseURL != replacement {
		t.Fatalf("repair did not take effect: %v", err)
	}
	if key, err := restarted.Svc.GetKey(ctx, prefs.ScopeEffective, "litellm"); err != nil || key != "test-key" {
		t.Fatal("gateway repair lost the saved key")
	}
}
