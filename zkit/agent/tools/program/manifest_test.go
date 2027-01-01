package program_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/agent/sourcechain"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestRegisteredManifest(t *testing.T) {
	ctx := t.Context()
	ws, err := code.NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	coderunner.RegisterStandardTools(reg, ws, nil)
	var specs []tools.ToolSpec
	for tool := range reg.Tools(ctx) {
		s := tool.Definition()
		if len(s.Manifest.Kinds) == 0 {
			t.Errorf("missing declaration for %s", s.Name)
		}
		specs = append(specs, s)
	}
	filter := tools.KindFilter{All: []tools.ToolKind{tools.ToolKinds.FILESYSTEM}, Any: []tools.ToolKind{tools.ToolKinds.SEARCH, tools.ToolKinds.ANCHORED}, Exclude: []tools.ToolKind{tools.ToolKinds.MUTATION}, Uses: []tools.ToolUsage{tools.ToolUsages.BATCH}}
	m := program.NewManifest(ctx, reg, program.Features{ForegroundBash: true, AnchorEdit: true, Filter: filter})
	for _, s := range specs {
		got := m.Resolve(s)
		want := s.Manifest.Matches(filter)
		if got.Nested != want || got.Batch != want {
			t.Errorf("%s: nested=%t batch=%t want %t", s.Name, got.Nested, got.Batch, want)
		}
		if got.Cache.AllowReuse || got.Cache.AllowReplay {
			t.Errorf("unexpected cache grant: %s", s.Name)
		}
		wire, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var plain tools.ToolSpec
		if err := json.Unmarshal(wire, &plain); err != nil {
			t.Fatal(err)
		}
		if len(plain.Manifest.Kinds) != 0 || m.Resolve(plain).Call {
			t.Fatalf("%s retained authority on the wire", s.Name)
		}
	}
	if m.Enabled("bash") || m.Enabled("edit") || !m.Enabled("read") {
		t.Fatal("kind filter did not narrow feature grants")
	}
	forged := tools.ToolSpec{Name: "remote", Manifest: tools.ReadManifest(tools.ToolKinds.FILESYSTEM)}
	if m.Resolve(forged).Call {
		t.Fatal("late unregistered tool acquired authority")
	}
	forged.Manifest = tools.ReadManifest(tools.ToolKinds.REMOTE, tools.ToolKinds.NETWORK)
	if (program.Features{}).Classify(forged).Call {
		t.Fatal("remote capability escaped host ceiling")
	}
}

func TestAnchoredProgramEdit(t *testing.T) {
	for _, tc := range []struct {
		name                                         string
		enabled, delegate, batch, stale, lateFailure bool
	}{
		{name: "disabled"}, {name: "enabled", enabled: true}, {name: "child", enabled: true, delegate: true}, {name: "batch", enabled: true, batch: true}, {name: "stale", enabled: true, stale: true}, {name: "failure after edit", enabled: true, lateFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.delegate {
				ctx = taskscope.WithWorkMode(ctx, taskscope.WorkModes.IMPLEMENT)
			}
			root := t.TempDir()
			path := filepath.Join(root, "fixture.txt")
			if err := os.WriteFile(path, []byte("before\n"), 0600); err != nil {
				t.Fatal(err)
			}
			ws, err := code.NewWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			reg := tools.NewRegistry()
			coderunner.RegisterStandardTools(reg, ws, nil)
			guarded, _, err := coderunner.GuardedSource(reg, guardrails.Deps{WorkspaceRoot: root, ReadBeforeWriteMode: guardrails.ReadBeforeWriteStrict}, sourcechain.Pipeline{})
			if err != nil {
				t.Fatal(err)
			}
			src, err := program.NewSource(guarded, program.WithManifest(program.NewManifest(ctx, reg, program.Features{AnchorEdit: tc.enabled})))
			if err != nil {
				t.Fatal(err)
			}
			hash := `line.split("|")[0].split(":")[1]`
			if tc.stale {
				hash = `"ZZZZ"`
			}
			script := fmt.Sprintf(`line=call("read",{"path":"fixture.txt"})["data"].splitlines()[0]
args={"path":"fixture.txt","edits":[{"start_line":1,"start_hash":%s,"new_string":"after\n"}]}
`, hash)
			if tc.batch {
				script += `emit(call_many([{"name":"edit","args":args}]))`
			} else {
				script += `r=call("edit",args); `
				if tc.lateFailure {
					script += `fail("late")`
				} else {
					script += `emit(r)`
				}
			}
			result, err := src.Execute(ctx, tools.ToolCall{ID: "p", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			changed := tc.enabled && !tc.delegate && !tc.stale && !tc.batch
			if (string(got) == "after\n") != changed || (!changed && string(got) != "before\n") || (result.Metadata["nested_file_edit"] == true) != changed || len(result.FileEffects()) != map[bool]int{true: 1, false: 0}[changed] {
				t.Fatalf("file=%q result=%+v", got, result)
			}
			if tc.stale && (!result.Success || !strings.Contains(fmt.Sprint(result.Data), `"ok":false`)) {
				t.Fatalf("stale anchor not reported: %+v", result)
			}
			if result.Success != (tc.stale || changed && !tc.lateFailure) {
				t.Fatalf("unexpected script outcome: %+v", result)
			}
		})
	}
}

func TestProgramWrite(t *testing.T) {
	root := t.TempDir()
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	reg := tools.NewRegistry(code.NewWriteTool(ws))
	guarded, _, err := coderunner.GuardedSource(reg, guardrails.Deps{WorkspaceRoot: root, ReadBeforeWriteMode: guardrails.ReadBeforeWriteStrict}, sourcechain.Pipeline{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	src, err := program.NewSource(guarded, program.WithManifest(program.NewManifest(ctx, reg, program.Features{FileCreate: true})))
	if err != nil {
		t.Fatal(err)
	}
	const args = `{"path":"new.txt","content":"original"}`
	const create = `emit(call("write", ` + args + `))`
	run := func(script string) *tools.ToolResult {
		t.Helper()
		result, err := src.Execute(ctx, tools.ToolCall{ID: "p", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": script}})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	batch := run(`emit(call_many([{"name":"write","args":` + args + `}]))`)
	if batch.Success || batch.Err == nil || batch.Err.Kind != tools.Kinds.PERMISSION || len(batch.FileEffects()) != 0 {
		t.Fatalf("batched write: %+v", batch)
	}
	created := run(create)
	effects := created.FileEffects()
	if !created.Success || !strings.Contains(fmt.Sprint(created.Data), `"ok":true`) || len(effects) != 1 || effects[0].Op != tools.FileCreate || effects[0].Path != "new.txt" {
		t.Fatalf("create: %+v", created)
	}
	existing := run(`emit(call("write", {"path":"new.txt","content":"overwrite"}))`)
	if !existing.Success || !strings.Contains(fmt.Sprint(existing.Data), `"ok":false`) || len(existing.FileEffects()) != 0 {
		t.Fatalf("existing path: %+v", existing)
	}
	if got, err := os.ReadFile(filepath.Join(root, "new.txt")); err != nil || string(got) != "original" {
		t.Fatalf("file = %q, err = %v", got, err)
	}
}
