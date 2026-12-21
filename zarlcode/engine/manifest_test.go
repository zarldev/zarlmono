package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestManifestInventory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := t.Context()
	settings := newMCPSettings(t)
	live := modeLive(t, t.TempDir(), nil, engine.WithSettings(settings))
	live.SetPlanMode(false)
	var base [32]byte
	for _, tc := range []struct {
		name       string
		bash, edit string
	}{{"default", "off", "off"}, {"shell", "on", "off"}, {"edit only", "off", "on"}, {"both", "on", "on"}} {
		t.Run(tc.name, func(t *testing.T) {
			for key, value := range map[string]string{prefs.KeyProgramForegroundBash: tc.bash, prefs.KeyProgramEdit: tc.edit} {
				if err := settings.Svc.SetSetting(ctx, prefs.ScopeWorkspace, key, value); err != nil {
					t.Fatal(err)
				}
			}
			ins := live.Inspect(ctx)
			assertNoInspectionErrors(t, ins)
			surface := ins.Surface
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
				if tc.name == "both" {
					t.Logf("%s kinds=%v direct=%t nested=%t call=%t batch=%t serial=%t schema=%d description=%d", e.Name, m.Kinds, m.Direct, m.Nested, m.Call, m.Batch, m.Serial, e.SchemaBytes, e.DescriptionBytes)
				}
			}
			want := 0
			if tc.edit == "on" {
				want++
			}
			if tc.bash == "on" {
				want++
			}
			matches := surface.Filter(tools.KindFilter{Any: []tools.ToolKind{tools.ToolKinds.ANCHORED, tools.ToolKinds.SHELL}, All: []tools.ToolKind{tools.ToolKinds.MUTATION}, Uses: []tools.ToolUsage{tools.ToolUsages.SERIAL, tools.ToolUsages.SINGLE}})
			if len(matches) != want {
				t.Fatalf("serial mutation count %d want %d", len(matches), want)
			}
			if strings.Contains(ins.PromptSystem, "bash(command)") != (tc.bash == "on") {
				t.Fatal("shell instructions disagree with manifest")
			}
			if strings.Contains(ins.PromptSystem, `call("edit", args)`) != (tc.edit == "on") {
				t.Fatal("edit instructions disagree with manifest")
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
			for _, tool := range req.Tools {
				if tool.Function.Name == "program" {
					desc := tool.Function.Description
					if !strings.Contains(desc, "emit([bash(") || strings.Contains(desc, "single-call") || strings.Contains(desc, "background?") {
						t.Error("misleading program guidance")
					}
				}
			}
			return modeCalls(namedModeCall("p", "program", `{"script":"emit([bash(c)['data'] for c in ['printf first', 'printf second']])"}`))
		}
		result = modeResult(req.Messages, "p")
		return modeCalls()
	})
	live := modeLive(t, t.TempDir(), p, engine.WithSettings(settings))
	live.SetPlanMode(false)
	if err := live.RunTurn(ctx, "check both markers"); err != nil {
		t.Fatal(err)
	}
	if requests != 2 || !strings.Contains(result, "first") || strings.Index(result, "first") >= strings.Index(result, "second") {
		t.Fatalf("ordered shell calls did not return in one program: %d %.120s", requests, result)
	}
}
