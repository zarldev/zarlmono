package preferences_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/preferences"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestProviders(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := filepath.Join(t.TempDir(), "workspace")
	if err := store.UpsertProvider(ctx, backends.StoredProvider{
		Name: "custom-route", DisplayName: "Custom Route", AdapterType: backends.AdapterTypes.OPENAICOMPATIBLE.String(),
		Enabled: true, DefaultModel: "alias-1", SeedModels: []string{"alias-1", "alias-2"},
	}); err != nil {
		t.Fatal(err)
	}
	// Ciphertext is deliberately not decryptable; only the credential row's
	// existence is relevant and neither bytes nor an endpoint may leak.
	secret := "never-include-this-token"
	if err := store.SetAPIKey(ctx, root, "custom-route", db.APIKeyCiphertext{Ciphertext: []byte(secret), Storage: db.APIKeyStorageVault}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAPIKey(ctx, "", "openai-codex", db.APIKeyCiphertext{Ciphertext: []byte(secret), Storage: db.APIKeyStorageVault}); err != nil {
		t.Fatal(err)
	}
	first, err := preferences.Providers(ctx, store, root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := preferences.Providers(ctx, store, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("unexpected provider counts: %d, %d", len(first), len(second))
	}
	names := make([]string, 0, len(first))
	byName := make(map[string]preferences.Provider)
	for i, p := range first {
		if p.Name != second[i].Name || p.Status != second[i].Status || p.DefaultModel != second[i].DefaultModel || !slices.Equal(p.Models, second[i].Models) {
			t.Fatalf("unstable provider at %d: %+v / %+v", i, p, second[i])
		}
		if strings.Contains(p.Name+p.Status+p.DefaultModel+strings.Join(p.Models, ""), secret) {
			t.Fatal("credential disclosed")
		}
		names = append(names, p.Name)
		byName[p.Name] = p
	}
	if !slices.IsSorted(names) || len(byName) != len(names) {
		t.Fatalf("provider names not sorted and unique: %v", names)
	}
	if got := byName["custom-route"]; got.Status != "configured" || got.DefaultModel != "alias-1" || !slices.Equal(got.Models, []string{"alias-1", "alias-2"}) {
		t.Fatalf("custom provider: %+v", got)
	}
	if got := byName["openai-codex"]; got.Status != "configured" || got.DefaultModel == "" || !slices.Contains(got.Models, got.DefaultModel) {
		t.Fatalf("codex provider: %+v", got)
	}
	if got := byName[backends.DefaultBuiltinName.String()]; got.Status != "local" {
		t.Fatalf("local provider: %+v", got)
	}
	if got := byName["litellm"]; got.Status != "not set" || len(got.Models) != 0 {
		t.Fatalf("LiteLLM should not borrow hosted or local model IDs: %+v", got)
	}
}

func TestProvidersInvalidLiteLLMGateway(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := t.TempDir()
	if err := store.SetSetting(ctx, root, prefs.KeyLiteLLMBaseURL, "https://user:secret@invalid.example/v1"); err != nil {
		t.Fatal(err)
	}
	providers, err := preferences.Providers(ctx, store, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range providers {
		if p.Name == "litellm" {
			if p.Status != "disabled" {
				t.Fatalf("invalid gateway status: %+v", p)
			}
			return
		}
	}
	t.Fatal("LiteLLM missing")
}
