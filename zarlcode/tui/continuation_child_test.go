package tui_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type interruptedChild struct {
	rootCalls, childCalls int
}

func (*interruptedChild) Name() string { return "openai" }

func (p *interruptedChild) Complete(ctx context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		if taskscope.DepthFrom(ctx) > 0 {
			p.childCalls++
			yield(llm.CompletionChunk{UsageReported: true, Usage: llm.Usage{PromptTokens: 7, CompletionTokens: 3, TotalTokens: 10}}, nil)
			panic("child stream interrupted")
		}
		p.rootCalls++
		var call llm.ToolCall
		switch p.rootCalls {
		case 1:
			call = llm.ToolCall{ID: "spawn-child", Type: "function", Function: llm.ToolCallFunction{Name: "agent_spawn", Arguments: `{"prompt":"inspect","mode":"explore"}`}}
		case 2:
			call = llm.ToolCall{ID: "await-child", Type: "function", Function: llm.ToolCallFunction{Name: "agent_await", Arguments: `{}`}}
		default:
			yield(llm.CompletionChunk{Content: "parent complete"}, nil)
			return
		}
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{call}, FinishReason: llm.FinishReasons.TOOLCALLS}, nil)
	}
}

func TestContinuationPersistsNestedUsage(t *testing.T) {
	ctx := t.Context()
	client := runnertest.NewClient([][]llm.CompletionChunk{
		{runnertest.ChunkToolCall("inspect", "program", `{"script":"emit([call('ls', {}), call('read', {'path':'absent.txt'})])"}`)},
		{runnertest.ChunkText("done")},
	})
	f, c := settledContinuation(t, tieredLiveProvider{client: client, check: func(llm.CompletionRequest) {}})
	base := f.ui.UsageSnapshot()
	if err := c.Continue(ctx, "inspect workspace"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store := reopenContinuationStore(t, f.storePath)
	row, err := store.GetSession(ctx, f.ui.SessionIdentity())
	if err != nil {
		t.Fatal(err)
	}
	var got engine.SessionUsageSnapshot
	if err := json.Unmarshal(row.LastUsageJSON, &got); err != nil {
		t.Fatal(err)
	}
	if got.ToolCalls != base.ToolCalls+1 || got.NestedCompleted != base.NestedCompleted+1 || got.NestedFailed != base.NestedFailed+1 ||
		got.NestedDuration <= base.NestedDuration || got.NestedTools["ls"] != 1 || got.NestedTools["read"] != 1 {
		t.Fatalf("tool delta = %d, nested success/failure = %d/%d, duration = %v, tools = %v",
			got.ToolCalls-base.ToolCalls, got.NestedCompleted-base.NestedCompleted, got.NestedFailed-base.NestedFailed, got.NestedDuration-base.NestedDuration, got.NestedTools)
	}
}

func TestContinuationSettlesInterruptedChild(t *testing.T) {
	ctx := t.Context()
	p := &interruptedChild{}
	f, c := settledContinuation(t, p)
	id := f.ui.SessionIdentity()
	base := f.ui.UsageSnapshot()
	if err := c.Continue(ctx, "delegate"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store := reopenContinuationStore(t, f.storePath)
	state, err := store.GetSessionResumeState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.PrepareSavedSession(state, id, f.ws.Root())
	if err != nil {
		t.Fatal(err)
	}
	s := prepared.Snapshot()
	if s.RecoveryNeeded || s.ExactHead == nil || s.ExactHead.PendingCheckpointID != "" || p.rootCalls != 3 || p.childCalls != 1 {
		t.Fatalf("unsettled turn or wrong dispatch count: root=%d child=%d", p.rootCalls, p.childCalls)
	}
	var childID string
	for _, e := range s.Transcript.Entries() {
		if e.Kind == transcript.EntryKinds.ENTRYSUBAGENT && e.Payload.Subagent == transcript.SubagentFailed {
			childID = e.TurnID
		}
	}
	if childID == "" {
		t.Fatal("missing failed child in durable transcript")
	}
	child, err := engine.ReadRecordedChildProviderAccounting(ctx, store, id, childID, 1)
	if err != nil || child.Usage == nil || child.Usage.TotalTokens != 10 {
		t.Fatalf("lost partial child usage: %v", err)
	}
	if _, err := engine.ReadRecordedProviderAccounting(ctx, store, id, child.OwnerRequestBatchID); err != nil {
		t.Fatalf("missing parent attempt: %v", err)
	}
	var usage engine.SessionUsageSnapshot
	if err := json.Unmarshal(state.Session.LastUsageJSON, &usage); err != nil || usage.In != base.In+7 || usage.Out != base.Out+3 {
		t.Fatalf("child not counted once: delta %d/%d err=%v", usage.In-base.In, usage.Out-base.Out, err)
	}
}
