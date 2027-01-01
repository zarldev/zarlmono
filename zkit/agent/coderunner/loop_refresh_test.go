package coderunner_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestLoopLeavesFailedReadsToDecompose(t *testing.T) {
	ws := loopTraceWorkspace(t)
	g := coderunner.NewLoopGuard(ws, func() bool { return false }, true)
	src := g.Observe(tools.NewRegistry(code.NewReadFileHLTool(ws)))
	ctx := taskscope.WithID(t.Context(), "missing-file")
	read := loopTraceRead("missing", 0)
	for range 4 {
		loopTraceAllow(t, g, ctx, read)
		result, err := src.Execute(ctx, read)
		if err != nil || result.Success {
			t.Fatalf("missing read: %v, %v", result, err)
		}
		loopTraceQuiet(t, "failure already owned by decompose", g.FinishBatch(ctx))
	}
	loopTraceWrite(t, ws, "now available")
	loopTraceAllow(t, g, ctx, read)
	loopTraceExecute(t, src, ctx, read)
	loopTraceQuiet(t, "fresh successful read", g.FinishBatch(ctx))
}
func TestLoopTargetedRefresh(t *testing.T) {
	ws := loopTraceWorkspace(t)
	loopTraceWrite(t, ws, "old")
	g := coderunner.NewLoopGuard(ws, func() bool { return false }, true)
	edit := tools.New(tools.ToolSpec{Name: "edit", Mutates: true}, func(_ context.Context, args fixturePath) (string, error) {
		if args.Path != "trace.txt" {
			return "", errors.New("stale anchor")
		}
		return "changed", ws.OSRoot().WriteFile(args.Path, []byte("new"), 0600)
	})
	src := g.Observe(tools.NewRegistry(code.NewReadFileHLTool(ws), edit))
	ctx := taskscope.WithID(t.Context(), "edit")
	read := loopTraceRead("before", 0)
	for range 2 {
		loopTraceExecute(t, src, ctx, read)
		g.FinishBatch(ctx)
	}
	loopTraceExecute(t, src, ctx, tools.ToolCall{ID: "write", ToolName: "edit", Arguments: tools.ToolParameters{"path": "trace.txt"}})
	g.FinishBatch(ctx)
	loopTraceAllow(t, g, ctx, read)
	if data := loopTraceExecute(t, src, ctx, read).Data; !strings.Contains(fmt.Sprint(data), "new") {
		t.Fatalf("stale read: %v", data)
	}
	g.FinishBatch(ctx)
	loopTraceExecute(t, src, ctx, read)
	g.FinishBatch(ctx)
	_, err := src.Execute(ctx, tools.ToolCall{ID: "stale", ToolName: "edit", Arguments: tools.ToolParameters{"path": "./trace.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	g.FinishBatch(ctx)
	loopTraceAllow(t, g, ctx, read)
}

func TestLoopOverlapStillAllowsNewRange(t *testing.T) {
	ws := loopTraceWorkspace(t)
	loopTraceWrite(t, ws, strings.Repeat("line\n", 14))
	g := coderunner.NewLoopGuard(ws, func() bool { return false }, true)
	src := g.Observe(tools.NewRegistry(code.NewReadFileHLTool(ws)))
	ctx := taskscope.WithID(t.Context(), "overlap")
	for fresh := 9; fresh < 14; fresh++ {
		for i := range 9 {
			loopTraceExecute(t, src, ctx, loopTraceRead(strconv.Itoa(i), i))
		}
		loopTraceExecute(t, src, ctx, loopTraceRead("new", fresh))
		loopTraceQuiet(t, "nine familiar ranges plus one new range", g.FinishBatch(ctx))
	}
	loopTraceReadBlocked(t, g, ctx, loopTraceRead("again", 0))
}

func TestLoopSpillRedirect(t *testing.T) {
	ws := loopTraceWorkspace(t)
	loopTraceWrite(t, ws, strings.Repeat("x", 8000))
	g := coderunner.NewLoopGuard(ws, func() bool { return false }, true)
	store := program.NewOutputStore()
	t.Cleanup(store.Close)
	reg := tools.NewRegistry(code.NewReadFileHLTool(ws), program.NewOutputReadTool(store))
	p, err := program.NewSource(g.Observe(reg), program.WithManifest(program.NewManifest(t.Context(), reg, program.Features{})), program.WithLimits(program.Limits{MaxOutputBytes: 512}), program.WithOutputRetainer(g.TrackOutputs(store)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := taskscope.WithID(t.Context(), "spill")
	call := tools.ToolCall{ID: "overflow", ToolName: "program", Arguments: tools.ToolParameters{"script": `emit(call("read",{"path":"trace.txt"}))`}}
	got, err := g.Observe(p).Execute(ctx, call)
	if err != nil || !got.ProgramFailure.ReceiptIssued {
		t.Fatalf("overflow: %v, %v", got.ProgramFailure, err)
	}
	g.FinishBatch(ctx)
	_, rest, ok := strings.Cut(got.Error, `receipt="`)
	if !ok {
		t.Fatalf("missing receipt: %s", got.Error)
	}
	receipt, _, _ := strings.Cut(rest, `"`)
	loopTraceExecute(t, g.Observe(reg), ctx, tools.ToolCall{ID: "page", ToolName: program.ToolNameOutputRead, Arguments: tools.ToolParameters{"receipt": receipt, "limit": 16}})
	g.FinishBatch(ctx)
	if err := g.CheckSingle(ctx, call); err == nil || !strings.Contains(err.Error(), receipt) || !strings.Contains(err.Error(), `"offset":16`) {
		t.Fatalf("missing existing receipt or cursor: %v", err)
	}
}
