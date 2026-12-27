package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestLiveOrchestrationRosterWithoutSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	wantSpawn := false
	requests := 0
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		requests++
		assertOrchestrationRequest(t, req, true, wantSpawn)
		return modeCalls()
	})
	live := modeLive(t, t.TempDir(), provider, engine.WithPromptProfile(engine.PromptProfiles.STANDARD))
	live.SetPlanMode(false)
	for _, step := range []struct {
		name  string
		depth int
		spawn bool
	}{
		{name: "constructor depth guard"},
		{name: "positive depth", depth: 1, spawn: true},
		{name: "zero depth withdraws delegation"},
	} {
		t.Run(step.name, func(t *testing.T) {
			// A positive host depth is required independently of SpawnEnabled.
			live.SetLimits(0, 0, 0, step.depth)
			wantSpawn = step.spawn
			inspection := live.Inspect(t.Context())
			assertNoInspectionErrors(t, inspection)
			assertOrchestrationPrompt(t, inspection.PromptSystem, true, wantSpawn)
			for name, want := range map[string]bool{"program": true, "agent_spawn": wantSpawn} {
				found := false
				for _, spec := range inspection.Tools {
					found = found || spec.Name.String() == name
				}
				if found != want {
					t.Errorf("default live tool %s present = %v, want %v", name, found, want)
				}
			}
			before := requests
			if err := live.RunTurn(t.Context(), "Report the available orchestration capabilities."); err != nil {
				t.Fatal(err)
			}
			if requests != before+1 {
				t.Fatalf("provider requests this turn = %d, want 1", requests-before)
			}
		})
	}
}

func TestLiveOrchestrationRosterSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	settings := newMCPSettings(t)
	wantProgram, wantSpawn := true, true
	requests := 0
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		requests++
		assertOrchestrationRequest(t, req, wantProgram, wantSpawn)
		return modeCalls()
	})
	live := modeLive(t, t.TempDir(), provider, engine.WithSettings(settings), engine.WithPromptProfile(engine.PromptProfiles.STANDARD))
	// Match the host composition: enabling a setting does not override zero depth.
	live.SetLimits(0, 0, 0, 1)
	live.SetPlanMode(false)
	for _, step := range []struct {
		name, program, spawn   string
		scope                  prefs.Scope
		wantProgram, wantSpawn bool
	}{
		{name: "defaults", wantProgram: true, wantSpawn: true},
		{name: "global both off", scope: prefs.ScopeGlobal, program: "off", spawn: "off"},
		{name: "workspace program only", scope: prefs.ScopeWorkspace, program: "on", spawn: "off", wantProgram: true},
		{name: "workspace spawn only", scope: prefs.ScopeWorkspace, program: "off", spawn: "on", wantSpawn: true},
		{name: "workspace both on", scope: prefs.ScopeWorkspace, program: "on", spawn: "on", wantProgram: true, wantSpawn: true},
		{name: "workspace both off", scope: prefs.ScopeWorkspace, program: "off", spawn: "off"},
	} {
		t.Run(step.name, func(t *testing.T) {
			if step.program != "" {
				for key, value := range map[string]string{prefs.KeyProgrammaticTools: step.program, prefs.KeySpawnEnabled: step.spawn} {
					if err := settings.Svc.SetSetting(t.Context(), step.scope, key, value); err != nil {
						t.Fatal(err)
					}
				}
			}
			wantProgram, wantSpawn = step.wantProgram, step.wantSpawn
			if settings.ProgrammaticTools(t.Context()) != wantProgram || settings.SpawnEnabled(t.Context()) != wantSpawn {
				t.Fatal("effective orchestration settings disagree with scope overrides")
			}
			inspection := live.Inspect(t.Context())
			assertNoInspectionErrors(t, inspection)
			for name, want := range map[string]bool{"program": wantProgram, "agent_spawn": wantSpawn} {
				found := false
				for _, spec := range inspection.Tools {
					found = found || spec.Name.String() == name
				}
				if found != want {
					t.Errorf("inspector tool %s present = %v, want %v", name, found, want)
				}
			}
			assertOrchestrationPrompt(t, inspection.PromptSystem, wantProgram, wantSpawn)
			if !inspection.Guardrails.PlanFirst || settings.ProgramForegroundBash(t.Context()) {
				t.Error("orchestration toggles changed plan-first or foreground-shell safety defaults")
			}
			before := requests
			if err := live.RunTurn(t.Context(), "Report the available orchestration capabilities."); err != nil {
				t.Fatal(err)
			}
			if requests != before+1 {
				t.Fatalf("provider requests this turn = %d, want 1", requests-before)
			}
		})
	}
}

func assertOrchestrationRequest(t *testing.T, req llm.CompletionRequest, program, spawn bool) {
	t.Helper()
	for name, want := range map[string]bool{"program": program, "agent_spawn": spawn, "write": true, "bash": true} {
		if got := requestHasTool(req, name); got != want {
			t.Errorf("provider tool %s present = %v, want %v", name, got, want)
		}
	}
	var system strings.Builder
	for _, message := range req.Messages {
		if message.Role == llm.RoleSystem {
			system.WriteString(message.Content)
			system.WriteByte('\n')
		}
	}
	if system.Len() == 0 {
		t.Fatal("provider request has no live system prompt")
	}
	assertOrchestrationPrompt(t, system.String(), program, spawn)
}

func assertOrchestrationPrompt(t *testing.T, prompt string, program, spawn bool) {
	t.Helper()
	for phrase, want := range map[string]bool{
		"Use `program` by default":                 program,
		"Use `agent_spawn` for larger independent": spawn,
	} {
		if got := strings.Contains(prompt, phrase); got != want {
			t.Errorf("live prompt contains %q = %v, want %v", phrase, got, want)
		}
	}
}
