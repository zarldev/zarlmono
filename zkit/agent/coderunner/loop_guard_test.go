package coderunner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/agent/sourcechain"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

type loopDispatchCounts struct{ reads, blocked, admitted atomic.Int32 }

func (c *loopDispatchCounts) Record(_ context.Context, out runner.ToolOutput) error {
	if out.Dispatched == nil {
		return errors.New("missing dispatch status")
	}
	if out.ToolName == "read" && *out.Dispatched {
		c.reads.Add(1)
	}
	if out.ToolName == "program" {
		if *out.Dispatched {
			c.admitted.Add(1)
		} else if !out.Success && strings.Contains(out.Error, "no_progress") {
			c.blocked.Add(1)
		}
	}
	return nil
}

func TestLoopRecoveryBoundary(t *testing.T) {
	for _, tc := range []struct {
		name                string
		enforce, structured bool
	}{
		{name: "trace script"}, {name: "guard script", enforce: true},
		{name: "trace calls", structured: true}, {name: "guard calls", enforce: true, structured: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enforce := tc.enforce
			root := t.TempDir()
			for _, path := range []string{"a", "b"} {
				if err := os.WriteFile(filepath.Join(root, path), []byte("canary-secret"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ws, err := code.NewWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			g := coderunner.NewLoopGuard(ws, func() bool { return false }, enforce)
			reg := tools.NewRegistry(code.NewReadFileHLTool(ws))
			src, _, err := g.GuardedSource(reg, guardrails.Deps{WorkspaceRoot: root}, sourcechain.Pipeline{})
			if err != nil {
				t.Fatal(err)
			}
			p, err := program.NewSource(src, program.WithManifest(program.NewManifest(t.Context(), reg, program.Features{})))
			if err != nil {
				t.Fatal(err)
			}
			a := `{"name":"read","args":{"path":"a"}}`
			b := `{"name":"read","args":{"limit":2000,"path":"b"}}`
			var turns [][]llm.CompletionChunk
			for i, pair := range []string{a + "," + b, b + "," + a, a, a} {
				script := `emit(call_many([` + pair + `]))`
				args := fmt.Sprintf(`{"script":%q}`, script)
				if tc.structured {
					args = `{"calls":[` + pair + `]}`
				}
				turns = append(turns, []llm.CompletionChunk{runnertest.ChunkToolCall(strconv.Itoa(i), "program", args)})
			}
			turns = append(turns, []llm.CompletionChunk{runnertest.ChunkText("done")})
			sink := &runnertest.Sink{}
			counts := &loopDispatchCounts{}
			r := runner.New(runnertest.NewClient(turns), runner.WithTools(g.Observe(p)), runner.WithBatchGuard(g), runner.WithSink(sink), runner.WithToolOutputSink(counts))
			result := r.Run(t.Context(), runner.TaskSpec{ID: "replay", Prompt: "inspect"})
			if enforce {
				if !errors.Is(result.Err, runner.ErrNoProgress) || !strings.Contains(result.Err.Error(), "Resume") || counts.reads.Load() != 5 || counts.admitted.Load() != 3 || counts.blocked.Load() != 1 {
					t.Fatalf("reads=%d admitted=%d blocked=%d err=%v", counts.reads.Load(), counts.admitted.Load(), counts.blocked.Load(), result.Err)
				}
			} else if result.Err != nil || counts.reads.Load() != 6 || counts.blocked.Load() != 0 {
				t.Fatalf("trace changed execution: %v; reads=%d", result.Err, counts.reads.Load())
			}
			for _, d := range sink.Diagnostics() {
				if strings.Contains(d.Message, "canary") {
					t.Fatal("raw observation escaped in diagnostic")
				}
			}
			if err := g.CheckSingle(taskscope.WithID(t.Context(), "replay"), tools.ToolCall{ToolName: "read", Arguments: tools.ToolParameters{"path": "a"}}); err != nil {
				t.Fatalf("task checkpoint survived cleanup: %v", err)
			}
		})
	}
}
