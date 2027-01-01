package program_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestGateAppliesToNestedCatalogueAndDispatch(t *testing.T) {
	ws, err := code.NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	reg := tools.NewRegistry()
	coderunner.RegisterStandardTools(reg, ws, nil)
	src, err := program.NewSource(reg, program.WithManifest(program.NewManifest(t.Context(), reg, program.Features{ForegroundBash: true})))
	if err != nil {
		t.Fatal(err)
	}
	ctx := tools.WithToolGate(t.Context(), func(s tools.ToolSpec) bool {
		return s.Name != code.ToolNameBash && s.Name != code.ToolNameRead
	})
	catalogue, err := tools.ResolveCatalogue(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	surface, err := catalogue.Surface("build", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range surface.Entries {
		if entry.Name == code.ToolNameBash || entry.Name == code.ToolNameRead {
			t.Fatalf("denied tool in catalogue: %s", entry.Name)
		}
	}
	for _, spec := range catalogue.Direct {
		if spec.Name == program.ToolName && (spec.ChangesWorkspace() || strings.Contains(spec.Description, "- read(") || strings.Contains(spec.Description, "- bash(")) {
			t.Fatal("interpreter still describes denied grants")
		}
	}
	for _, script := range []string{`emit(call_many([{"name":"read","args":{"path":"missing"}}]))`, `emit(call("bash", {"command":"echo forbidden"}))`} {
		res, err := src.Execute(ctx, tools.ToolCall{ID: "gate", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
		if err != nil || res.Success || res.Err == nil || res.Err.Kind != tools.Kinds.PERMISSION {
			t.Fatalf("denied script %q: %+v, %v", script, res, err)
		}
	}
}

func TestProgramEnumerationNarrowsTaskScope(t *testing.T) {
	ctx := t.Context()
	ws, err := code.NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	reg := tools.NewRegistry()
	coderunner.RegisterStandardTools(reg, ws, nil)
	receipt := tools.ToolSpec{Name: "result_get", Manifest: tools.ReceiptManifest(true)}
	if err := reg.Register(tools.New(receipt, func(context.Context, struct{}) (string, error) { return "receipt", nil })); err != nil {
		t.Fatal(err)
	}
	ceiling := program.NewManifest(ctx, reg, program.Features{ForegroundBash: true, AnchorEdit: true, FileCreate: true, ResultGet: true})
	src, err := program.NewSource(reg, program.WithManifest(ceiling))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		ctx  context.Context
		root bool
	}{
		{"root", ctx, true},
		{"depth", taskscope.WithDepth(ctx, 1), false},
		{"explore", taskscope.WithWorkMode(ctx, taskscope.WorkModes.EXPLORE), false},
		{"verify", taskscope.WithWorkMode(ctx, taskscope.WorkModes.VERIFY), false},
		{"implement", taskscope.WithWorkMode(ctx, taskscope.WorkModes.IMPLEMENT), false},
		{"root again", ctx, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			direct := map[tools.ToolName]bool{}
			found := false
			for tool := range src.Tools(tc.ctx) {
				spec := tool.Definition()
				direct[spec.Name] = true
				if spec.Name != program.ToolName {
					continue
				}
				found = true
				effective := program.ToolManifest(tool)
				if !effective.Enabled("read") || spec.ChangesWorkspace() != tc.root || spec.DispatchBarrier != tc.root || (spec.Access() == tools.WorkspaceAccesses.WRITE) != tc.root {
					t.Fatalf("program scope: %+v", spec)
				}
				for _, name := range []tools.ToolName{"bash", "edit", "write", "result_get"} {
					if effective.Enabled(name) != tc.root || strings.Contains(spec.Description, "\n- "+name.String()+"(") != tc.root {
						t.Errorf("%s disagrees with root=%t", name, tc.root)
					}
					if !ceiling.Enabled(name) {
						t.Errorf("enumeration changed registration ceiling for %s", name)
					}
				}
			}
			if !found || !direct["bash"] || !direct["edit"] || !direct["write"] || !direct["result_get"] {
				t.Fatalf("direct tools no longer left to host gate: %v", direct)
			}
			result, err := src.Execute(tc.ctx, tools.ToolCall{ID: "read", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": `emit(call_many([{"name":"ls"},{"name":"ls"}]))`}})
			if err != nil || !result.Success {
				t.Fatalf("read batch: %+v %v", result, err)
			}
			if !tc.root {
				result, err = src.Execute(tc.ctx, tools.ToolCall{ID: "shell", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": `emit(call("bash",{"command":"printf denied"}))`}})
				if err != nil || result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.PERMISSION {
					t.Fatalf("dispatch guard: %+v %v", result, err)
				}
			}
		})
	}
}
