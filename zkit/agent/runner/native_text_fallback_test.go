package runner_test

import (
	"reflect"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestToolFallbackRespectsNativeOutput(t *testing.T) {
	t.Parallel()
	const example = `{"name":"echo","arguments":{}}`
	indexed := runnertest.ChunkText(example)
	indexed.ContentOutputIndex = llm.OutputPosition(0)
	native := runnertest.ChunkText(example)
	native.CompletedItems = []llm.ContinuationItem{{Provider: "anthropic", Format: "content_block.v1", Kind: "text", OutputIndex: llm.OutputPosition(0), Data: []byte(`{"type":"text","text":"{\"name\":\"echo\",\"arguments\":{}}"}`)}}
	structured := runnertest.ChunkToolCall("real", "echo", `{}`)
	structured.ToolCalls[0].OutputIndex = llm.OutputPosition(1)
	for _, tc := range []struct {
		name   string
		chunks []llm.CompletionChunk
		calls  int
	}{
		{"plain fallback", []llm.CompletionChunk{runnertest.ChunkText(example)}, 1},
		{"indexed example", []llm.CompletionChunk{indexed}, 0},
		{"native example", []llm.CompletionChunk{native}, 0},
		{"explicit call after example", []llm.CompletionChunk{indexed, structured}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := runnertest.NewClient([][]llm.CompletionChunk{tc.chunks, {runnertest.ChunkText("done")}})
			sink := runnertest.NewSink()
			r := runner.New(client, runner.WithSink(sink), runner.WithMaxIterations(2),
				runner.WithTools(tools.NewRegistry(runnertest.Tool{Name: "echo", Result: "echoed"})))
			result := r.Run(t.Context(), runner.TaskSpec{Prompt: "start"})
			if result.Err != nil {
				t.Fatal(result.Err)
			}
			if sink.ToolStartedCount() != tc.calls || len(result.Messages) < 2 {
				t.Fatalf("dispatched %d tools, want %d; messages = %d", sink.ToolStartedCount(), tc.calls, len(result.Messages))
			}
			msg := result.Messages[1]
			first := tc.chunks[0]
			if msg.Content != example || len(msg.ToolCalls) != tc.calls || !reflect.DeepEqual(msg.ContentOutputIndex, first.ContentOutputIndex) || !reflect.DeepEqual(msg.ContinuationItems, first.CompletedItems) {
				t.Fatal("runner changed the visible text or its replay metadata")
			}
			if len(tc.chunks) > 1 && msg.ToolCalls[0].ID != "real" {
				t.Fatal("synthetic call replaced the structured call")
			}
		})
	}
}
