package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestCompletionVerificationScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		paths    []string
		commands []string
		pending  string // empty means all changed code was checked
	}{
		{"unrelated package", []string{"api/main.go"}, []string{"go test ./ui"}, "api"},
		{"nested package", []string{"api/client/main.go"}, []string{"go test ./api"}, "api/client"},
		{"path boundary", []string{"api2/main.go"}, []string{"go test ./api/..."}, "api2"},
		{"multiple packages", []string{"api/x.go", "ui/y.go"}, []string{"go test ./api ./ui"}, ""},
		{"accumulate checks", []string{"api/x.go", "ui/y.go"}, []string{"go test ./api", "go vet ./ui"}, ""},
		{"file target", []string{"api/a.go", "api/b.go"}, []string{"go test api/a.go"}, "api"},
		{"file pair", []string{"api/a.go", "api/b.go"}, []string{"go test api/a.go api/b.go"}, ""},
		{"module", []string{"app/api/client.go"}, []string{"GOWORK=off CGO_ENABLED=0 go test -C app -count=1 -run '^TestClient$' ./api/..."}, ""},
		{"module boundary", []string{"other/app.go"}, []string{"go test -C app ./..."}, "other"},
		{"working directory", []string{"app/api/client.go"}, []string{"cd app && go test ./api"}, ""},
		{"implicit current package", []string{"pkg/a.go"}, []string{"go test"}, "pkg"},
		{"masked failure", []string{"pkg/a.go"}, []string{"go test ./... || true"}, "pkg"},
		{"pipeline", []string{"pkg/a.go"}, []string{"go test ./... | tail"}, "pkg"},
		{"dynamic target", []string{"pkg/a.go"}, []string{"go test $PACKAGES"}, "pkg"},
		{"no execution", []string{"pkg/a.go"}, []string{"go test -list . ./..."}, "pkg"},
		{"build excludes tests", []string{"pkg/a_test.go"}, []string{"go build ./pkg"}, "pkg"},
		{"language isolation", []string{"web/view.ts", "pkg/a.go"}, []string{"go test ./..."}, "web"},
		{"python directory", []string{"api/example.py"}, []string{"python3 -m pytest -q api"}, ""},
		{"javascript file", []string{"web/x.js"}, []string{"node --check web/x.js"}, ""},
		{"javascript other file", []string{"web/y.js"}, []string{"node --check web/x.js"}, "web"},
		{"node tests", []string{"web/a.ts"}, []string{"cd web && npm test"}, ""},
		{"rust tests", []string{"src/lib.rs"}, []string{"cargo test"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := engine.NewCompletionEvidence()
			for _, path := range tc.paths {
				recordEdit(e, path)
			}
			for _, cmd := range tc.commands {
				recordCheck(e, cmd, 0)
			}
			q := engine.NewPlanAwareTurnQualityWithStore(nil, func() bool { return false }, e)
			got := q.Inspect("done", nil).Correction
			if tc.pending == "" && got != "" || tc.pending != "" && !strings.Contains(got, "./"+tc.pending) {
				t.Fatalf("correction = %q, expected pending scope %q", got, tc.pending)
			}
		})
	}
}

func recordEdit(e *engine.CompletionEvidence, path string) {
	e.Record(tools.ToolCall{ToolName: code.ToolNameEdit}, tools.Success("", "", tools.NewFileEffect(tools.FileModify, path)), nil)
}

func recordCheck(e *engine.CompletionEvidence, cmd string, exit int) {
	e.Record(tools.ToolCall{ToolName: code.ToolNameBash, Arguments: tools.ToolParameters{"command": cmd}}, tools.Success("", "", tools.NewProcessEffect(cmd, exit)), nil)
}

func TestScopedEvidenceInvalidation(t *testing.T) {
	t.Parallel()
	e := engine.NewCompletionEvidence()
	recordEdit(e, "api/client.go")
	recordEdit(e, "web/front.go")
	recordCheck(e, "go test ./...", 0)
	recordEdit(e, "README.md")
	quality := func() string {
		return engine.NewPlanAwareTurnQualityWithStore(nil, func() bool { return false }, e).Inspect("done", nil).Correction
	}
	if got := quality(); got != "" {
		t.Fatalf("doc edit invalidated verified code: %q", got)
	}
	recordEdit(e, "web/front.go")
	recordCheck(e, "go test ./api", 0)
	if got := quality(); !strings.Contains(got, "./web") || strings.Contains(got, "./api") {
		t.Fatalf("wrong pending scope: %q", got)
	}
	recordCheck(e, "go test ./web", 0)
	if got := quality(); got != "" {
		t.Fatalf("independent scope lost: %q", got)
	}
	recordCheck(e, "go test ./api", 1)
	recordCheck(e, "go test ./web", 0)
	if got := quality(); !strings.Contains(got, "./api") {
		t.Fatalf("unrelated green check masked failure: %q", got)
	}
}

func TestNestedProgramEvidenceOrder(t *testing.T) {
	t.Parallel()
	edit := tools.NewFileEffect(tools.FileModify, "api/main.go")
	check := tools.NewProcessEffect("go test ./api", 0)
	for _, tc := range []struct {
		name    string
		effects []tools.Effect
		pending bool
	}{
		{"check after edit", []tools.Effect{edit, check}, false},
		{"edit after check", []tools.Effect{check, edit}, true},
		{"late failure", []tools.Effect{edit, check, tools.NewProcessEffect("go test ./api", 1)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := engine.NewCompletionEvidence()
			e.Record(tools.ToolCall{ToolName: program.ToolName}, tools.Success("", "", tc.effects...), nil)
			q := engine.NewPlanAwareTurnQualityWithStore(nil, func() bool { return false }, e)
			if got := q.Inspect("done", nil).Correction; (got != "") != tc.pending {
				t.Fatalf("correction = %q, pending = %t", got, tc.pending)
			}
		})
	}
}

func TestVerificationScopeBoundaries(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"go test ./... && echo done", "go test -C /elsewhere ./...", "go -C /elsewhere test ./...", "go test ./... | cat", "! go test ./...", "go test ./... &", "go test ./...; true", "go test ./... -help", "node --check -v", "go test -C ../other ./...", "go test ./$(echo other)"} {
		if engine.IsVerificationCommand(command) {
			t.Errorf("unexpected evidence: %q", command)
		}
	}
	e := engine.NewCompletionEvidence()
	rename := tools.NewFileEffect(tools.FileRename, "new/name.go")
	rename.File.FromPath = "old/name.go"
	e.Record(tools.ToolCall{ToolName: code.ToolNameEdit}, tools.Success("", "", rename), nil)
	recordCheck(e, "go test ./new", 0)
	snapshot := e.Snapshot()
	if len(snapshot.UnverifiedPaths) != 1 || snapshot.UnverifiedPaths[0] != "old/name.go" {
		t.Fatalf("rename: %+v", snapshot)
	}
	snapshot.UnverifiedPaths[0] = "other"
	if got := e.Snapshot().UnverifiedPaths[0]; got != "old/name.go" {
		t.Fatalf("snapshot affected later state: %s", got)
	}
	cmd := "go test ./old"
	effect := tools.NewProcessEffect(cmd, 0)
	effect.Process.TimedOut = true
	e.Record(tools.ToolCall{ToolName: program.ToolName}, tools.Success("", "", effect), nil)
	if got := e.Snapshot(); got.VerificationPassed || len(got.UnverifiedPaths) != 1 {
		t.Fatalf("timed out: %+v", got)
	}
}

func TestVerificationHintsDoNotInterpolateUntrustedInput(t *testing.T) {
	t.Parallel()
	e := engine.NewCompletionEvidence()
	recordEdit(e, "pkg/$(echo unsafe)/x.go")
	q := engine.NewPlanAwareTurnQualityWithStore(nil, func() bool { return false }, e)
	if got := q.Inspect("done", nil).Correction; got != engine.VerifyAfterChangeCorrection {
		t.Fatalf("unexpected suggestion: %q", got)
	}
	recordCheck(e, "TOKEN=not-for-prompts go test ./pkg/...", 1)
	if got := e.Snapshot().VerificationCommand; got != "go test ./pkg/..." {
		t.Fatalf("unexpected command: %q", got)
	}
}

// A successful root go test ./... does not exercise a nested module.
func TestLiveVerificationRespectsNestedModule(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	for file, contents := range map[string]string{
		"go.mod":        "module example.org/root\n\ngo 1.25\n",
		"root.go":       "package root\n",
		"nested/go.mod": "module example.org/nested\n\ngo 1.25\n",
	} {
		if err := os.WriteFile(filepath.Join(root, file), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		calls++
		switch calls {
		case 1:
			return modeCalls(namedModeCall("nested-edit", "write", `{"path":"nested/file.go","content":"package nested\n"}`))
		case 2:
			return modeCalls(namedModeCall("root-check", "bash", `{"command":"go test ./..."}`))
		case 3:
			if got := modeResult(req.Messages, "root-check"); !strings.Contains(got, "example.org/root") {
				t.Errorf("root test did not execute: %q", got)
			}
		case 4:
			if !strings.Contains(req.Messages[len(req.Messages)-1].Content, "go test -C ./nested .") {
				t.Error("missing suggestion for unverified module")
			}
		}
		return modeCalls()
	})
	live := modeLive(t, root, provider)
	live.SetPlanMode(false)
	if err := live.RunTurn(t.Context(), "Create the nested source and check the package."); err != nil {
		t.Fatal(err)
	}
	if calls != 4 {
		t.Fatalf("provider calls = %d, want one correction after the root test", calls)
	}
}
