package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestFallbackExploreProgramWithRootOptIns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	settings := newMCPSettings(t)
	for key, value := range map[string]string{
		prefs.KeyProgramForegroundBash: "on", prefs.KeySpawnFallback: "parent",
		prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
		prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
		prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
	} {
		setMCPSetting(t, settings, key, value)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("fallback-read-marker\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rootRequests, childRequests := 0, 0
	provider := modeProvider(func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
		if taskscope.DepthFrom(ctx) > 0 {
			childRequests++
			if taskscope.WorkModeFrom(ctx) != taskscope.WorkModes.EXPLORE {
				t.Error("fallback lost Explore mode")
			}
			if !requestHasTool(req, "program") {
				t.Error("Explore fallback lost read-only program")
			}
			for _, tool := range req.Tools {
				if tool.Function.Name == "program" {
					desc := tool.Function.Description
					if !strings.Contains(desc, "\n- read(") || strings.Contains(desc, "\n- bash(") || strings.Contains(desc, "\n- edit(") || strings.Contains(desc, "\n- write(") {
						t.Errorf("fallback program capabilities: %s", desc)
					}
				}
			}
			if childRequests == 1 {
				return modeCalls(namedModeCall("child-read", "program", `{"script":"emit(call_many([{'name':'read','args':{'path':'fixture.txt'}},{'name':'read','args':{'path':'fixture.txt'}}]))"}`))
			}
			result := modeResult(req.Messages, "child-read")
			if strings.Count(result, "fallback-read-marker") != 2 || strings.Count(result, `"ok":true`) != 2 {
				t.Errorf("fallback read batch: %s", result)
			}
			return modeCalls()
		}
		rootRequests++
		switch rootRequests {
		case 1:
			for _, tool := range req.Tools {
				if tool.Function.Name == "program" && (!strings.Contains(tool.Function.Description, "\n- bash(") || !strings.Contains(tool.Function.Description, "\n- edit(") || !strings.Contains(tool.Function.Description, "\n- write(")) {
					t.Error("root opt-ins were not active")
				}
			}
			return modeCalls(namedModeCall("spawn", "agent_spawn", `{"agent":"missing-fallback-fixture","prompt":"read fixture.txt twice in one batch","mode":"explore"}`))
		case 2:
			return modeCalls(namedModeCall("await", "agent_await", `{"timeout_seconds":10}`))
		default:
			return modeCalls()
		}
	})
	live := modeLive(t, root, provider, engine.WithSettings(settings))
	live.SetPlanMode(false)
	live.SetLimits(0, 8, 4, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := live.RunTurn(ctx, "delegate the read-only fixture"); err != nil {
		t.Fatal(err)
	}
	if childRequests != 2 {
		t.Fatalf("child requests=%d want 2", childRequests)
	}
}
