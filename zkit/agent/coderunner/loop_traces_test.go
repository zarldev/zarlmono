package coderunner_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestLoopGuardTraceForegroundBashRedToGreen(t *testing.T) {
	g := coderunner.NewLoopGuard(loopTraceWorkspace(t), func() bool { return false }, false)
	ctx := taskscope.WithID(t.Context(), "smoke")
	var output string
	dispatches := 0
	// A completed bash call is successful at the tool boundary even if its
	// command exits nonzero. The guard has to notice the changed outcome.
	src := g.Observe(tools.NewRegistry(tools.New(tools.ToolSpec{Name: code.ToolNameBash},
		func(context.Context, code.BashArgs) (string, error) {
			dispatches++
			return output, nil
		})))
	for i, step := range []struct {
		label, output string
		repeats       int
	}{
		{label: "first red", output: "FAIL\n[exit 1]"},
		{label: "still red", output: "FAIL\n[exit 1]", repeats: 1},
		{label: "now green", output: "PASS\n[exit 0]"},
		{label: "still green", output: "PASS\n[exit 0]", repeats: 1},
		{label: "green again", output: "PASS\n[exit 0]", repeats: 2},
	} {
		output = step.output
		call := tools.ToolCall{
			ID:       tools.ToolCallID(step.label),
			ToolName: code.ToolNameBash,
			Arguments: tools.ToolParameters{
				"command": "fixture-smoke-test", "description": step.label,
			},
		}
		loopTraceAllow(t, g, ctx, call)
		if got := loopTraceExecute(t, src, ctx, call).Data; got != step.output || dispatches != i+1 {
			t.Fatalf("%s: output = %q, fake dispatches = %d; want %q and %d", step.label, got, dispatches, step.output, i+1)
		}
		decision := g.FinishBatch(ctx)
		if step.repeats == 0 {
			loopTraceQuiet(t, step.label, decision)
		} else {
			loopTraceRepeat(t, step.label, decision, step.repeats, 1, true)
		}
	}
}

func TestLoopGuardTraceBashOutputWaitAndCursorProgress(t *testing.T) {
	g := coderunner.NewLoopGuard(loopTraceWorkspace(t), func() bool { return false }, false)
	synctest.Test(t, func(t *testing.T) {
		ctx := taskscope.WithID(t.Context(), "watch")
		snapshot := code.OutputSnapshot{ID: "fake-watch", Running: true}
		src := g.Observe(tools.NewRegistry(tools.New(tools.ToolSpec{Name: code.ToolNameBashOutput},
			func(_ context.Context, args code.BashOutputArgs) (code.BashOutputResult, error) {
				out := snapshot
				if uint64(args.StdoutCursor) < out.StdoutCursor {
					out.Stdout = []string{"watch update"}
				}
				if uint64(args.StderrCursor) < out.StderrCursor {
					out.Stderr = []string{"watch update"}
				}
				return code.BashOutputResult{Snapshot: out}, nil
			})))
		var stdout, stderr uint64
		polls := 0
		poll := func() runner.BatchDecision {
			t.Helper()
			polls++
			call := tools.ToolCall{
				ID:       tools.ToolCallID(fmt.Sprintf("poll-%d", polls)),
				ToolName: code.ToolNameBashOutput,
				Arguments: tools.ToolParameters{
					"process_id": string(snapshot.ID), "stdout_cursor": int(stdout), "stderr_cursor": int(stderr),
				},
			}
			loopTraceAllow(t, g, ctx, call)
			data := loopTraceExecute(t, src, ctx, call).Data
			out, ok := data.(code.BashOutputResult)
			if !ok || !out.Snapshot.Running || out.Snapshot.StdoutCursor != snapshot.StdoutCursor || out.Snapshot.StderrCursor != snapshot.StderrCursor {
				t.Fatalf("poll %d: got %+v, want running snapshot with cursors (%d, %d)", polls, data, snapshot.StdoutCursor, snapshot.StderrCursor)
			}
			stdout, stderr = out.Snapshot.StdoutCursor, out.Snapshot.StderrCursor
			return g.FinishBatch(ctx)
		}
		quietPolls := func(label string) {
			t.Helper()
			for range 4 {
				loopTraceQuiet(t, label, poll())
			}
		}
		quietPolls("unchanged running process within its initial wait")

		// All sleeps advance the synctest clock. Each cursor advance must
		// renew the wait beyond the previous 30-second deadline.
		time.Sleep(25 * time.Second)
		snapshot.StdoutCursor++
		loopTraceQuiet(t, "stdout advances", poll())
		time.Sleep(6 * time.Second)
		quietPolls("unchanged after the initial deadline, with recent stdout")

		time.Sleep(20 * time.Second)
		snapshot.StderrCursor++
		loopTraceQuiet(t, "stderr advances", poll())
		time.Sleep(5 * time.Second)
		quietPolls("unchanged after the stdout deadline, with recent stderr")

		time.Sleep(30 * time.Second)
		loopTraceQuiet(t, "first stalled poll after the renewed wait", poll())
		loopTraceRepeat(t, "running but stalled beyond the renewed wait", poll(), 1, 1, true)
	})
}

func TestLoopGuardTraceDeduplicatesParallelReadsAtJoin(t *testing.T) {
	ws := loopTraceWorkspace(t)
	loopTraceWrite(t, ws, "first\nsecond\n")
	g := coderunner.NewLoopGuard(ws, func() bool { return false }, false)
	src := g.Observe(tools.NewRegistry(code.NewReadFileHLTool(ws)))
	ctx := taskscope.WithID(t.Context(), "parallel")
	read := loopTraceRead("initial", 0)
	loopTraceExecute(t, src, ctx, read)
	loopTraceQuiet(t, "initial read", g.FinishBatch(ctx))

	join := func(batch string) runner.BatchDecision {
		t.Helper()
		var group sync.WaitGroup
		start := make(chan struct{})
		// Without deduplication, these copies would drown out the new range:
		// 10 of 11 calls are familiar, but only 1 of 2 distinct reads is.
		for i := range 11 {
			call := loopTraceRead(fmt.Sprintf("%s-%d", batch, i), i/10)
			group.Go(func() {
				<-start
				res, err := src.Execute(ctx, call)
				if err != nil || res == nil || !res.Success {
					t.Errorf("parallel read %s: result = %+v, err = %v", call.ID, res, err)
				}
			})
		}
		close(start)
		group.Wait()
		return g.FinishBatch(ctx)
	}
	loopTraceQuiet(t, "parallel repeats plus one fresh range", join("mixed"))
	loopTraceRepeat(t, "both ranges now familiar", join("replay"), 1, 2, true)
	loopTraceQuiet(t, "empty second join", g.FinishBatch(ctx))
	loopTraceAllow(t, g, ctx, read) // Trace-only evidence never preempts a read.
}

func TestLoopGuardTraceWindowAndTaskCleanup(t *testing.T) {
	ws := loopTraceWorkspace(t)
	loopTraceWrite(t, ws, strings.Repeat("line\n", 17))
	g := coderunner.NewLoopGuard(ws, func() bool { return false }, true)
	src := g.Observe(tools.NewRegistry(code.NewReadFileHLTool(ws)))
	expired := taskscope.WithID(t.Context(), "expired")
	retained := taskscope.WithID(t.Context(), "retained")
	read := loopTraceRead("target", 0)
	settle := func(ctx context.Context, call tools.ToolCall) runner.BatchDecision {
		t.Helper()
		loopTraceAllow(t, g, ctx, call)
		loopTraceExecute(t, src, ctx, call)
		return g.FinishBatch(ctx)
	}
	for _, ctx := range []context.Context{expired, retained} {
		label := string(taskscope.IDFrom(ctx))
		loopTraceQuiet(t, label+" first read", settle(ctx, read))
		loopTraceRepeat(t, label+" second read", settle(ctx, read), 1, 1, false)
		for i := 1; i <= 15; i++ {
			call := loopTraceRead(fmt.Sprintf("range-%d", i), i)
			loopTraceQuiet(t, label+" new range", settle(ctx, call))
		}
	}
	// The last observation of the target is exactly 16 batches back in
	// retained, and 17 back in expired. No reads cross the task boundary.
	loopTraceQuiet(t, "evict the last target read", settle(expired, loopTraceRead("range-16", 16)))
	loopTraceReadBlocked(t, g, retained, read)
	loopTraceQuiet(t, "evicted target is new again", settle(expired, read))
	loopTraceRepeat(t, "reseed evicted target", settle(expired, read), 1, 1, false)

	g.ForgetTask("retained")
	loopTraceReadBlocked(t, g, expired, read)
	loopTraceQuiet(t, "reused task has no previous evidence", settle(retained, read))
	loopTraceRepeat(t, "reused task builds independent evidence", settle(retained, read), 1, 1, false)
}

func loopTraceWorkspace(t *testing.T) code.Workspace {
	t.Helper()
	ws, err := code.NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ws.Close(); err != nil {
			t.Error(err)
		}
	})
	return ws
}

func loopTraceWrite(t *testing.T, ws code.Workspace, content string) {
	t.Helper()
	if err := ws.OSRoot().WriteFile("trace.txt", []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func loopTraceRead(id string, offset int) tools.ToolCall {
	return tools.ToolCall{
		ID:        tools.ToolCallID(id),
		ToolName:  code.ToolNameRead,
		Arguments: tools.ToolParameters{"path": "trace.txt", "offset": offset, "limit": 1},
	}
}

func loopTraceExecute(t *testing.T, src tools.Source, ctx context.Context, call tools.ToolCall) *tools.ToolResult {
	t.Helper()
	res, err := src.Execute(ctx, call)
	if err != nil || res == nil || !res.Success {
		t.Fatalf("%s %s: result = %+v, err = %v", call.ToolName, call.ID, res, err)
	}
	return res
}

func loopTraceAllow(t *testing.T, g *coderunner.LoopGuard, ctx context.Context, call tools.ToolCall) {
	t.Helper()
	if err := g.CheckSingle(ctx, call); err != nil {
		t.Fatalf("task %s, check %s: %v", taskscope.IDFrom(ctx), call.ID, err)
	}
}

func loopTraceReadBlocked(t *testing.T, g *coderunner.LoopGuard, ctx context.Context, call tools.ToolCall) {
	t.Helper()
	err := g.CheckSingle(ctx, call)
	var rejection *tools.Error
	if !errors.As(err, &rejection) || rejection.Kind != tools.Kinds.VALIDATION || rejection.Op != "no_progress" {
		t.Fatalf("task %s, check %s = %v; want no_progress validation", taskscope.IDFrom(ctx), call.ID, err)
	}
}

func loopTraceQuiet(t *testing.T, label string, got runner.BatchDecision) {
	t.Helper()
	if got != (runner.BatchDecision{}) {
		t.Fatalf("%s: decision = %+v; want no loop signal", label, got)
	}
}

func loopTraceRepeat(t *testing.T, label string, got runner.BatchDecision, count, distinct int, trace bool) {
	t.Helper()
	prefix := fmt.Sprintf("%d of %d observations unchanged", distinct, distinct)
	if got.Count != count || got.Trace != trace || !strings.HasPrefix(got.Message, prefix) {
		t.Fatalf("%s: decision = %+v; want count %d, trace %t, and %q", label, got, count, trace, prefix)
	}
}
