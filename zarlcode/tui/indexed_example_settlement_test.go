package tui_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

const indexedExample = `{"name":"example_not_a_tool","arguments":{}}`

type indexedExampleProvider struct{}

func (indexedExampleProvider) Name() string { return "openai-codex" }
func (indexedExampleProvider) Complete(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		text := indexedExample
		if req.Messages[len(req.Messages)-1].Role == llm.RoleTool {
			text = "done"
		}
		yield(llm.CompletionChunk{Content: text, ContentOutputIndex: llm.OutputPosition(2)}, nil)
	}
}

func TestLiveTurnIndexedExampleSettlement(t *testing.T) {
	f := newBeforeFixture(t)
	p := indexedExampleProvider{}
	f.live.SetProviderSpec(p, engine.ProviderSpec{Name: p.Name(), Model: "test-model"})
	var revision uint64
	for _, prompt := range []string{"show an example", "show another"} {
		settleRewindTurn(t, f, prompt)
		if err := f.ui.FlushSessionPersistence(t.Context()); err != nil {
			t.Fatalf("settle: %v; %s", err, f.ui.ToastText())
		}
		stored, err := f.store.GetSessionResumeState(t.Context(), f.ui.SessionIdentity())
		if err != nil {
			t.Fatal(err)
		}
		head, err := rewind.DecodeResume(stored.Session.ContextJSON)
		if err != nil {
			t.Fatal(err)
		}
		if head.Revision <= revision || len(head.Context) == 0 || !reflect.DeepEqual(head.Context, f.live.ContextSnapshot()) {
			t.Fatal("stored conversation did not advance with the live turn")
		}
		revision = head.Revision
		last := head.Context[len(head.Context)-1]
		if last.Content != indexedExample || len(last.ToolCalls) != 0 || last.ContentOutputIndex == nil || *last.ContentOutputIndex != 2 {
			t.Fatal("example was not retained as indexed text")
		}
	}
}
