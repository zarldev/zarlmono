package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestProgramForegroundBashSetting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	settings := newMCPSettings(t)
	var result string
	first := true
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		if first {
			first = false
			return modeCalls(namedModeCall("write-check", "program", `{"script":"emit(bash('touch guarded-test')['error'])"}`))
		}
		if modeResult(req.Messages, "shell") == "" {
			if !strings.Contains(modeResult(req.Messages, "write-check"), "plan_first") {
				t.Error("nested mutation was not refused by the task's plan-first guard")
			}
			return modeCalls(namedModeCall("shell", "program", `{"script":"emit([bash('printf first')['ok'], call('bash', {'command':'printf second'})['ok']])"}`))
		}
		result = modeResult(req.Messages, "shell")
		return modeCalls()
	})
	live := modeLive(t, t.TempDir(), provider, engine.WithSettings(settings))
	live.SetPlanMode(false)
	if settings.ProgramForegroundBash(ctx) {
		t.Fatal("foreground shell defaulted on")
	}
	if err := settings.Svc.SetSetting(ctx, prefs.ScopeGlobal, prefs.KeyProgramForegroundBash, "on"); err != nil {
		t.Fatal(err)
	}
	ins := live.Inspect(ctx)
	if !strings.Contains(ins.PromptSystem, "bash(command)") || strings.Contains(ins.PromptSystem, "Keep mutation tools and shell direct") {
		t.Fatal("prompt did not follow the effective setting")
	}
	if err := live.RunTurn(ctx, "check foreground shell"); err != nil {
		t.Fatal(err)
	}
	if result != "[true,true]" {
		t.Fatalf("foreground call: %.160s", result)
	}
	if err := settings.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyProgramForegroundBash, "off"); err != nil {
		t.Fatal(err)
	}
	for _, spec := range live.Inspect(ctx).Tools {
		if spec.Name != "program" {
			continue
		}
		if strings.Contains(spec.Description, "\n- bash(") {
			t.Fatal("workspace override did not withdraw nested shell")
		}
		if !spec.AffectsWorkspace || !strings.Contains(spec.Description, "\n- write(") {
			t.Fatal("shell override also withdrew file changes")
		}
	}
}
