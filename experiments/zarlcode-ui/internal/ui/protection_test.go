package ui_test

import (
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

func TestEditablePreferences(t *testing.T) {
	launch := sessionLaunch(t, sessionModel{})
	s := openScreen(t, launch)
	s.click("start-settings")
	u := s.v.UI
	for _, group := range []struct {
		category string
		keys     []string
	}{
		{"category-5", []string{prefs.KeyProgramForegroundBash, prefs.KeyProgramEdit, prefs.KeyEnableBackground}},
		{"category-6", []string{prefs.KeyPlanFirst, prefs.KeyReadBeforeWrite, prefs.KeyTestEditGuard, prefs.KeyImprovementGuard, prefs.KeySkillHints, prefs.KeyShellGuard, prefs.KeySandbox, prefs.KeySudoAskpass, prefs.KeyVerifyTests, prefs.KeyVerifyAttempts}},
		{"category-7", []string{prefs.KeyEnableComputer}},
		{"category-8", []string{prefs.KeyEnableMCP, prefs.KeyMCPToolExposure}},
	} {
		s.click(group.category)
		for _, key := range group.keys {
			if !u.FocusWidget("setting-"+key) || !u.Visible("reset-"+key) {
				t.Fatalf("no editable control for %s", key)
			}
		}
	}
	s.click("category-6")
	s.click("settings-search")
	u.TextInput("plan_first")
	s.frames(3)
	s.click("setting-plan_first")
	u.KeyDown(f.KeyUp, false)
	u.KeyUp(f.KeyUp, false)
	u.KeyDown(f.KeyEnter, false)
	u.KeyUp(f.KeyEnter, false)
	s.frames(3)
	s.click("settings-apply")
	svc := prefs.NewService(launch.Store, nil, launch.Root)
	if got, err := svc.GetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyPlanFirst); err != nil || got.Value != "on" {
		t.Fatalf("plan first: %q, %v", got.Value, err)
	}
}

func TestProtectionDialog(t *testing.T) {
	launch := sessionLaunch(t, sessionModel{})
	launch.VaultDir = t.TempDir()
	ctx := t.Context()
	svc := prefs.NewService(launch.Store, nil, launch.Root)
	if _, err := svc.DisableCredentialProtection(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetKey(ctx, prefs.ScopeGlobal, "fixture", "disposable"); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("start-settings")
	s.click("settings-search")
	u := s.v.UI
	u.TextInput("credential_protection")
	s.frames(3)
	mode := func(want string) {
		t.Helper()
		got, err := svc.CredentialProtection(ctx)
		if err != nil || got != want {
			t.Fatalf("mode=%q want=%q err=%v notice=%q", got, want, err, s.text("settings-notice"))
		}
	}
	open := func() {
		t.Helper()
		s.click("setting-credential_protection")
		s.frames(6)
		if !u.Visible("vault-confirm") {
			t.Fatal("no confirmation", s.text("settings-notice"))
		}
	}
	const pass = "fixture-only-passphrase"
	enter := func(id, text string) {
		t.Helper()
		s.click(id)
		u.TextInput(text)
		s.frames(3)
		if strings.Contains(s.accessible(), text) || s.text(id) != "" {
			t.Fatal("password visible in inspection")
		}
	}
	open()
	enter("vault-pass", pass)
	s.click("vault-cancel")
	mode(prefs.CredentialProtectionOff)
	open()
	enter("vault-pass", pass)
	enter("vault-repeat", pass)
	s.click("vault-apply")
	s.wait()
	mode(prefs.CredentialProtectionPassphrase)
	if ok, err := svc.HasVaultBackedKeys(ctx); err != nil || !ok {
		t.Fatal("fixture not encrypted", err)
	}
	open()
	enter("vault-pass", "incorrect-fixture")
	s.click("vault-apply")
	s.wait()
	mode(prefs.CredentialProtectionPassphrase)
	if !strings.Contains(s.text("settings-notice"), "incorrect") {
		t.Fatal("wrong password diagnostic", s.text("settings-notice"))
	}
	open()
	enter("vault-pass", pass)
	s.click("vault-apply")
	s.wait()
	mode(prefs.CredentialProtectionOff)
	if value, err := svc.GetKey(ctx, prefs.ScopeGlobal, "fixture"); err != nil || value != "disposable" {
		t.Fatal("credential round trip failed", err)
	}
}
