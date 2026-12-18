package prefs_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestLiteLLMBaseURL(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc := prefs.NewService(store, nil, t.TempDir())
	const root = "https://gateway.example/litellm"
	if err := svc.SetLiteLLMBaseURL(ctx, "  "+root+"/v1/ "); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"localhost:4000", "ftp://example.com", "https:///path", "https://example.com:65536",
		"https://user:secret@example.com", root + "?key=secret", root + "#secret", root + "/v1/chat/completions",
	} {
		if err := svc.SetLiteLLMBaseURL(ctx, raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("expected a redacted validation error for %q", raw)
		}
	}
	if got, err := svc.GetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyLiteLLMBaseURL); err != nil || got.Value != root {
		t.Fatalf("stored gateway = %q, %v", got.Value, err)
	}
	if err := svc.SetLiteLLMBaseURL(ctx, " "); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyLiteLLMBaseURL); !errors.Is(err, prefs.ErrNotFound) {
		t.Fatalf("cleared gateway error = %v", err)
	}
	if err := svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyLiteLLMBaseURL, root+"?token=secret"); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.LiteLLMBaseURL(ctx); got != "" || !errors.Is(err, prefs.ErrInvalidLiteLLMGateway) || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected empty endpoint and a redacted validation error")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.LiteLLMBaseURL(ctx); err == nil || errors.Is(err, prefs.ErrInvalidLiteLLMGateway) {
		t.Fatalf("store failure treated as a repairable endpoint: %v", err)
	}
}
