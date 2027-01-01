package preferences_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/preferences"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

func TestCatalogCoverage(t *testing.T) {
	fields := preferences.Catalog()
	seen := make(map[string]preferences.Field, len(fields))
	sections := []string{"providers", "models & routing", "response", "context & limits", "agents", "tools & processes", "guardrails", "web & browser", "mcp servers", "desktop", "diagnostics & updates"}
	for _, f := range fields {
		if f.Key == "" || f.Label == "" || f.Help == "" || !slices.Contains(sections, f.Section) || f.Label != strings.ToLower(f.Label) {
			t.Errorf("incomplete field: %+v", f)
		}
		if _, ok := seen[f.Key]; ok {
			t.Errorf("duplicate key: %s", f.Key)
		}
		seen[f.Key] = f
	}
	for _, key := range []string{prefs.KeyProvider, prefs.KeyModel, prefs.KeyMainPlanProvider, prefs.KeyMainPlanModel,
		prefs.KeyMainBuildProvider, prefs.KeyMainBuildModel, prefs.KeyLiteLLMBaseURL, prefs.KeyAgent,
		prefs.KeyTemperature, prefs.KeyTextVerbosity, prefs.KeyCodexEffort, prefs.KeyServiceTier,
		prefs.KeyMaxIterations, prefs.KeyResponseTimeout, prefs.KeyReserveTokens, prefs.KeyToolResultMaxKB,
		prefs.KeyToolResultMaxLines, prefs.KeyCompactionMode, prefs.KeyCompactEngine, prefs.KeyCompactProvider,
		prefs.KeyCompactModel, prefs.KeySpawnEnabled, prefs.KeySpawnMaxIterations, prefs.KeySpawnAwaitTimeout,
		prefs.KeySpawnAwaitMaxTimeout, prefs.KeySpawnMaxDepth, prefs.KeyFanoutCap, prefs.KeySpawnFanoutCap,
		prefs.KeySpawnDefaultExploreAgent, prefs.KeySpawnDefaultVerifyAgent, prefs.KeySpawnDefaultImplementAgent,
		prefs.KeySpawnDefaultExploreProvider, prefs.KeySpawnDefaultExploreModel, prefs.KeySpawnDefaultVerifyProvider,
		prefs.KeySpawnDefaultVerifyModel, prefs.KeySpawnDefaultImplementProvider, prefs.KeySpawnDefaultImplementModel,
		prefs.KeySpawnExploreMaxIterations, prefs.KeySpawnVerifyMaxIterations, prefs.KeySpawnImplementMaxIterations,
		prefs.KeySpawnMaxConcurrent, prefs.KeySpawnMaxRuntime, prefs.KeySpawnFallback, prefs.KeyProgramParallel,
		prefs.KeyPlanFirst, prefs.KeyReadBeforeWrite, prefs.KeyTestEditGuard, prefs.KeyImprovementGuard,
		prefs.KeySkillHints, prefs.KeyDecomposeJudge, prefs.KeyJudgeProvider, prefs.KeyJudgeModel,
		prefs.KeyShellGuard, prefs.KeySandbox, prefs.KeyVerifyTests, prefs.KeyVerifyAttempts,
		prefs.KeyCredentialProtection, prefs.KeySudoAskpass, prefs.KeyEnableWeb, prefs.KeyEnableComputer,
		prefs.KeyProgrammaticTools, prefs.KeyProgramOutputRecovery, prefs.KeyProgramEdit,
		prefs.KeyProgramForegroundBash, prefs.KeyEnableMCP, prefs.KeyMCPToolExposure, prefs.KeyEnableBackground,
		prefs.KeySearchProvider, prefs.KeySearxngURL, prefs.KeyChromeBinPath, prefs.KeyComputerBrowserVisible,
		prefs.KeyEditor, prefs.KeyMaxAliveProcesses, prefs.KeyProcessOutputBuffer, prefs.KeyTheme,
		prefs.KeyConfirmQuit, prefs.KeyNotificationSounds, prefs.KeyPprofAddr, prefs.KeyTraceFile,
		prefs.KeyUpgradeSource, prefs.KeyUpgradeRestart, prefs.KeyUpgradeDryRun, prefs.KeyUpgradeBinPath} {
		if _, ok := seen[key]; !ok {
			t.Errorf("missing persisted key: %s", key)
		}
	}
	if len(fields) != 83 {
		t.Errorf("field count = %d, want 83", len(fields))
	}
	for _, key := range []string{prefs.KeySandbox, prefs.KeyShellGuard, prefs.KeyProgramEdit, prefs.KeyProgramForegroundBash,
		prefs.KeyReadBeforeWrite, prefs.KeyTestEditGuard, prefs.KeySudoAskpass, prefs.KeyEnableComputer, prefs.KeyEnableMCP,
		prefs.KeyEnableBackground, prefs.KeyPlanFirst, prefs.KeyImprovementGuard, prefs.KeySkillHints, prefs.KeyMCPToolExposure,
		prefs.KeyVerifyTests, prefs.KeyVerifyAttempts} {
		for _, value := range append(seen[key].Choices, "") {
			if err := preferences.Validate(key, value); err != nil {
				t.Errorf("editable setting %s = %q: %v", key, value, err)
			}
		}
	}
	if _, ok := seen[prefs.KeyActiveSession]; ok {
		t.Error("active session must not appear")
	}
	fields[0].Label = "changed"
	for i := range fields {
		if fields[i].Key == prefs.KeyCodexEffort {
			fields[i].Choices[0] = "changed"
			break
		}
	}
	fresh := preferences.Catalog()
	if fresh[0].Label == "changed" {
		t.Error("catalog aliases returned rows")
	}
	for _, f := range fresh {
		if f.Key == prefs.KeyCodexEffort && f.Choices[0] == "changed" {
			t.Error("catalog aliases returned choices")
		}
	}
}

func TestCatalogValidate(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		valid      bool
	}{
		{prefs.KeyMaxIterations, "1000", true},
		{prefs.KeyMaxIterations, "1001", false},
		{prefs.KeySpawnMaxRuntime, "604801", false},
		{prefs.KeySpawnMaxDepth, "16", true},
		{prefs.KeySpawnMaxDepth, "17", false},
		{prefs.KeyReserveTokens, "-1", false},
		{prefs.KeyReserveTokens, "abc", false},
		{prefs.KeyReserveTokens, "", true},
		{prefs.KeyTemperature, "0.2", true},
		{prefs.KeyTemperature, "NaN", false},
		{prefs.KeyTemperature, "1.5", false},
		{prefs.KeyCompactionMode, "manual", true},
		{prefs.KeyCompactionMode, "unsafe", false},
		{prefs.KeyProvider, "custom-backend", true},
		{prefs.KeyMainPlanModel, "custom-model", true},
		{prefs.KeyLiteLLMBaseURL, "https://gateway.example/api", true},
		{prefs.KeyLiteLLMBaseURL, "https://user:secret@gateway.example", false},
		{prefs.KeyLiteLLMBaseURL, "https://gateway.example?token=secret", false},
		{prefs.KeyLiteLLMBaseURL, "http://localhost:99999", false},
		{prefs.KeySandbox, "", true},
		{prefs.KeySandbox, "unrecognized", false},
		{prefs.KeyVerifyAttempts, "3", true},
		{prefs.KeyVerifyAttempts, "0", false},
		{prefs.KeyVerifyAttempts, "text", false},
		{prefs.KeyVerifyTests, "go test ./...", true},
		{prefs.KeyVerifyTests, "one\ntwo", false},
		{prefs.KeyCredentialProtection, prefs.CredentialProtectionOff, false},
		{prefs.KeyProgramEdit, "on", true},
		{prefs.KeyActiveSession, "session", false},
		{"token", "secret", false},
	} {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			if err := preferences.Validate(tc.key, tc.value); (err == nil) != tc.valid {
				t.Errorf("Validate(%q, %q) = %v; valid=%t", tc.key, tc.value, err, tc.valid)
			}
		})
	}
}
