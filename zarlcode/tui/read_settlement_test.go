package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type readPastEndProvider struct{}

func (readPastEndProvider) Name() string { return "openai-codex" }
func (readPastEndProvider) Complete(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		for _, m := range req.Messages {
			if m.Role == llm.RoleTool {
				yield(runnertest.ChunkText("done"), nil)
				return
			}
		}
		call := runnertest.ChunkToolCall("eof", "program", `{"script":"emit(call('read', {'path':'sample', 'offset':10})['data'])"}`)
		call.ToolCalls[0].OutputIndex = llm.OutputPosition(0)
		yield(call, nil)
	}
}

func TestLiveTurnReadPastEndSettlement(t *testing.T) {
	f := newBeforeFixture(t)
	if err := os.WriteFile(filepath.Join(f.ws.Root(), "sample"), []byte("line\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := readPastEndProvider{}
	f.live.SetProviderSpec(p, engine.ProviderSpec{Name: p.Name(), Model: "gpt-5.6"})
	var revision uint64
	for _, prompt := range []string{"inspect", "continue"} {
		settleRewindTurn(t, f, prompt)
		if err := f.ui.FlushSessionPersistence(t.Context()); err != nil {
			t.Fatal(err)
		}
		live := f.live.ContextSnapshot()
		found := false
		for _, m := range live {
			if m.Role == llm.RoleTool && m.ToolCallID == "eof" {
				found = true
				if m.Content != "" {
					t.Fatalf("expected empty result, got %d bytes", len(m.Content))
				}
			}
		}
		if !found {
			t.Fatalf("no read result in %d live messages", len(live))
		}
		if err := rewind.ValidateContext(live, p.Name()); err != nil {
			t.Error(err)
		}
		stored, err := f.store.GetSessionResumeState(t.Context(), f.ui.SessionIdentity())
		if err != nil {
			t.Fatal(err)
		}
		head, err := rewind.DecodeResume(stored.Session.ContextJSON)
		if err != nil {
			t.Fatal(err)
		}
		if head.Revision <= revision || !reflect.DeepEqual(head.Context, live) {
			t.Fatal("SQLite head did not advance with live history")
		}
		revision = head.Revision
	}
}
