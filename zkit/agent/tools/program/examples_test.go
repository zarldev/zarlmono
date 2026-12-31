package program_test

import (
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

//go:embed EXAMPLES.md
var examples string

func exampleBlock(t *testing.T, language string) string {
	t.Helper()
	_, rest, found := strings.Cut(examples, "```"+language+"\n")
	block, _, closed := strings.Cut(rest, "\n```")
	if !found || !closed {
		t.Fatalf("missing %s example", language)
	}
	return block
}

func TestDocumentedBatch(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skipf("ripgrep unavailable: %v", err)
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "internal"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "internal", "server.go")
	body := "package internal\ntype Handler struct{}\ntype HandlerExtra struct{}\n// Handler\n// Handler\n// Handler\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ws.Close(); err != nil {
			t.Error(err)
		}
	})
	reg := tools.NewRegistry(code.NewReadFileHLTool(ws), code.NewGrepTool(ws))
	src, err := program.NewSource(reg, program.WithManifest(program.NewManifest(t.Context(), reg, program.Features{})))
	if err != nil {
		t.Fatal(err)
	}
	call := tools.ToolCall{ID: "batch", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": exampleBlock(t, "starlark")}}
	res, err := src.Execute(t.Context(), call)
	if err != nil || !res.Success {
		t.Fatalf("example: %v %v", res, err)
	}
	out := res.Data.(program.Result).Output.([]any)
	read := out[0].(string)
	if !strings.HasPrefix(read, "internal/server.go\n2:") || !strings.Contains(read, "|type Handler struct{}") || strings.Contains(read, "// Handler") {
		t.Fatalf("narrow read: %s", read)
	}
	locations, err := json.Marshal(out[1])
	if err != nil {
		t.Fatal(err)
	}
	if string(locations) != `{"locations":[["internal/server.go",2],["internal/server.go",4],["internal/server.go",5]],"truncated":true}` {
		t.Fatalf("locations: %s", locations)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	res, err = src.Execute(t.Context(), call)
	if err != nil || !res.Success {
		t.Fatalf("missing input: %v %v", res, err)
	}
	if got := res.Data.(program.Result).Output.([]any)[0]; !strings.Contains(got.(string), "server.go") {
		t.Fatalf("missing read error: %v", got)
	}
}

func TestDocumentedDirectRecovery(t *testing.T) {
	t.Parallel()
	store := program.NewOutputStore()
	t.Cleanup(store.Close)
	reg := tools.NewRegistry(program.NewOutputReadTool(store))
	src, err := program.NewSource(reg, program.WithManifest(program.NewManifest(t.Context(), reg, program.Features{})), program.WithOutputRetainer(store))
	if err != nil {
		t.Fatal(err)
	}
	result, err := src.Execute(t.Context(), tools.ToolCall{ID: "outer", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": `emit("x" * 65535)`}})
	if err != nil || result.Success || !result.ProgramFailure.ReceiptIssued {
		t.Fatalf("expected retained overflow: %v %v", result, err)
	}
	var args tools.ToolParameters
	if err := json.Unmarshal([]byte(exampleBlock(t, "json")), &args); err != nil {
		t.Fatal(err)
	}
	if args["receipt"] != "<issued receipt>" {
		t.Fatal("expected a receipt placeholder")
	}
	args["receipt"] = outputReceipt(t, result.Error)
	var joined strings.Builder
	for {
		res, err := src.Execute(t.Context(), tools.ToolCall{ID: "page", ToolName: program.ToolNameOutputRead, Arguments: args})
		if err != nil || !res.Success || len(res.AdmissionReferences) != 0 {
			t.Fatalf("direct reader: %v %v", res, err)
		}
		page := res.Data.(program.OutputPage)
		if len(page.Content) == 0 || len(page.Content) > 4096 || page.NextOffset != joined.Len()+len(page.Content) {
			t.Fatal("incorrect page boundary")
		}
		joined.WriteString(page.Content)
		if page.Done {
			break
		}
		args["offset"] = page.NextOffset
	}
	if joined.String() != `"`+strings.Repeat("x", 65535)+`"` {
		t.Fatal("joined output changed")
	}
}
