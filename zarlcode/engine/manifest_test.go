package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestCatalogueGateControlsInspectionAndLiveRequest(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := runner.WithToolGate(t.Context(), func(spec tools.ToolSpec) bool {
		return spec.Name != "agent_spawn" && spec.Name != "grep" && spec.Name != "bash"
	})
	settings := newMCPSettings(t)
	setMCPSetting(t, settings, prefs.KeyProgramForegroundBash, "on")
	var preview string
	calls := 0
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		calls++
		if requestHasTool(req, "agent_spawn") || requestHasTool(req, "bash") || !requestHasTool(req, "program") {
			t.Error("wire tools did not respect gate")
		}
		if len(req.Messages) == 0 || req.Messages[0].Content != preview {
			t.Error("system prompt differs from preview")
		}
		return modeCalls()
	})
	live := modeLive(t, t.TempDir(), provider, engine.WithSettings(settings))
	live.SetLimits(0, 0, 0, 1)
	live.SetPlanMode(false)
	ins := live.Inspect(ctx)
	assertNoInspectionErrors(t, ins)
	preview = ins.PromptSystem
	if strings.Contains(preview, "agent_spawn") || strings.Contains(preview, "bash(command)") {
		t.Fatal("preview advertised denied capabilities")
	}
	for _, entry := range ins.Surface.Entries {
		switch entry.Name {
		case "bash", "agent_spawn", "grep":
			t.Errorf("denied tool in surface: %s", entry.Name)
		}
	}
	if err := live.RunTurn(ctx, "List capabilities."); err != nil || calls != 1 {
		t.Fatalf("run: %v calls=%d", err, calls)
	}
}

func TestManifestInventory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	settings := newMCPSettings(t)
	live := modeLive(t, t.TempDir(), nil, engine.WithSettings(settings))
	live.SetPlanMode(false)
	var base [32]byte
	for _, tc := range []struct {
		name, bash string
		deny       tools.ToolName
	}{
		{name: "default", bash: "off"},
		{name: "shell", bash: "on"},
		{name: "deny edit", bash: "off", deny: "edit"},
		{name: "deny write", bash: "off", deny: "write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setMCPSetting(t, settings, prefs.KeyProgramForegroundBash, tc.bash)
			ctx := runner.WithToolGate(ctx, func(spec tools.ToolSpec) bool { return spec.Name != tc.deny })
			ins := live.Inspect(ctx)
			assertNoInspectionErrors(t, ins)
			surface := ins.Surface
			if len(ins.ToolMetadata) == 0 {
				t.Fatal("missing trusted tool metadata snapshot")
			}
			if len(surface.Entries) == 0 || surface.Identity != live.Inspect(ctx).Surface.Identity {
				t.Fatal("missing or unstable inventory")
			}
			if tc.name == "default" {
				base = surface.Identity
			} else if base == surface.Identity {
				t.Fatal("feature changed without updating identity")
			}
			t.Logf("%s: roster=%dB direct=%d total=%d", tc.name, ins.RosterBytes, len(ins.Tools), len(surface.Entries))
			for _, e := range surface.Entries {
				m := e.Manifest
				if len(m.Kinds) == 0 {
					t.Errorf("unclassified local tool %s", e.Name)
				}
				if m.Batch && (m.Serial || m.RootOnly || m.Has(tools.ToolKinds.MUTATION)) {
					t.Errorf("unsafe batch %s", e.Name)
				}
				if m.Cache.AllowReplay || m.Cache.AllowReuse {
					t.Errorf("implicit reuse %s", e.Name)
				}
				if tc.name == "shell" {
					t.Logf("%s kinds=%v direct=%t nested=%t call=%t batch=%t serial=%t schema=%d description=%d", e.Name, m.Kinds, m.Direct, m.Nested, m.Call, m.Batch, m.Serial, e.SchemaBytes, e.DescriptionBytes)
				}
			}
			want := 2
			if tc.deny != "" {
				want--
			}
			if tc.bash == "on" {
				want++
			}
			matches := surface.Filter(tools.KindFilter{All: []tools.ToolKind{tools.ToolKinds.MUTATION}, Uses: []tools.ToolUsage{tools.ToolUsages.SERIAL, tools.ToolUsages.SINGLE}})
			if len(matches) != want {
				t.Fatalf("serial mutation count %d want %d", len(matches), want)
			}
			if strings.Contains(ins.PromptSystem, "bash(command)") != (tc.bash == "on") {
				t.Fatal("shell instructions disagree with manifest")
			}
			if strings.Contains(ins.PromptSystem, `call("edit", args)`) != (tc.deny != "edit") {
				t.Fatal("edit instructions disagree with manifest")
			}
			for _, spec := range ins.Tools {
				if spec.Name == "program" {
					for _, name := range []tools.ToolName{"write", "edit"} {
						if strings.Contains(spec.Description, "\n- "+name.String()+"(") != (tc.deny != name) {
							t.Errorf("nested %s disagrees with gate", name)
						}
					}
				}
			}
			wire, err := json.Marshal(ins.Tools)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(wire), `"Manifest"`) || strings.Contains(string(wire), `"AllowReplay"`) {
				t.Fatal("internal capability metadata entered the provider roster")
			}
		})
	}
}

func TestProgramMultiCommandWire(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile engine.PromptProfile
		script  string
	}{
		{name: "compact ordered batch", profile: engine.PromptProfiles.LEAN, script: `{"script":"emit(call_many([{'name':'bash','args':{'command':c}} for c in ['printf first','printf second']]))"}`},
		{name: "standard sequential helpers", profile: engine.PromptProfiles.STANDARD, script: `{"script":"emit([bash(c)['data'] for c in ['printf first', 'printf second']])"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testProgramMultiCommandWire(t, tc.profile, tc.script)
		})
	}
}

func testProgramMultiCommandWire(t *testing.T, profile engine.PromptProfile, script string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	settings := newMCPSettings(t)
	if err := settings.Svc.SetSetting(ctx, prefs.ScopeGlobal, prefs.KeyProgramForegroundBash, "on"); err != nil {
		t.Fatal(err)
	}
	var result string
	requests := 0
	p := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		requests++
		if requests == 1 {
			if !requestHasTool(req, "program") || !requestHasTool(req, "bash") {
				t.Error("expected direct shell and program on the wire")
			}
			if len(req.Messages) == 0 || !strings.Contains(req.Messages[0].Content, "prefer one `call_many` for independent foreground checks") {
				t.Error("missing ordered shell routing in system prompt")
			}
			for _, tool := range req.Tools {
				if tool.Function.Name == "program" {
					desc := tool.Function.Description
					if !strings.Contains(desc, "Ordered batch example:") || strings.Count(desc, "'name':'bash'") != 2 ||
						!strings.Contains(desc, "'name':'read'") || strings.Contains(desc, "emit([bash(") ||
						strings.Contains(desc, "single-call") || strings.Contains(desc, "background?") {
						t.Error("misleading program guidance")
					}
				}
			}
			return modeCalls(namedModeCall("p", "program", script))
		}
		result = modeResult(req.Messages, "p")
		return modeCalls()
	})
	live := modeLive(t, t.TempDir(), p, engine.WithSettings(settings), engine.WithPromptProfile(profile))
	live.SetPlanMode(false)
	if err := live.RunTurn(ctx, "check both markers"); err != nil {
		t.Fatal(err)
	}
	if requests != 2 || !strings.Contains(result, "first") || strings.Index(result, "first") >= strings.Index(result, "second") {
		t.Fatalf("ordered shell calls did not return in one program: %d %.120s", requests, result)
	}
}
