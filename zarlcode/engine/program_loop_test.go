package engine_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

type loopSink struct {
	runner.NopSink
	reads atomic.Int32
	ended []runner.ConversationEnded
}

func (*loopSink) DiffEvent(diffrecorder.DiffEvent) {}
func (*loopSink) PlanUpdated(string, code.Plan)    {}

func (s *loopSink) OnConversationEnded(_ context.Context, e runner.ConversationEnded) {
	s.ended = append(s.ended, e)
}

func (s *loopSink) OnToolCompleted(_ context.Context, e runner.ToolCompleted) {
	if e.ToolName == "read" && e.ParentToolID != "" {
		s.reads.Add(1)
	}
}

func TestProgramLoopBoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	write := func(path, content string) {
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("a", "first\nsecond")
	write("b", "other")
	sink := &loopSink{}
	requests := 0
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		requests++
		a := `{"name":"read","args":{"path":"a","limit":1}}`
		b := `{"name":"read","args":{"path":"b","limit":1}}`
		pair := a + "," + b
		switch requests {
		case 2:
			pair = b + "," + a
		case 4:
			if got := modeResult(req.Messages, "p3"); !strings.Contains(got, "no_progress") || sink.reads.Load() != 4 {
				t.Errorf("third batch: %q; nested reads=%d", got, sink.reads.Load())
			}
			write("a", "changed\nsecond")
		case 5:
			if got := modeResult(req.Messages, "p4"); !strings.Contains(got, "changed") {
				t.Errorf("fresh verification: %q", got)
			}
			pair = strings.Replace(a, `"limit":1`, `"offset":1,"limit":1`, 1)
		case 6:
			if got := modeResult(req.Messages, "p5"); !strings.Contains(got, "second") {
				t.Errorf("new range: %q", got)
			}
			return modeCalls()
		}
		return modeCalls(namedModeCall(fmt.Sprintf("p%d", requests), "program", fmt.Sprintf(`{"script":%q}`, `emit(call_many([`+pair+`]))`)))
	})
	live := modeLive(t, root, provider, engine.WithLiveSink(sink))
	if err := live.RunTurn(t.Context(), "inspect two files"); err != nil {
		t.Fatal(err)
	}
	if requests != 6 || sink.reads.Load() != 7 {
		t.Fatalf("requests=%d reads=%d", requests, sink.reads.Load())
	}
}

func TestLoopPauseAndResume(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	sink := &loopSink{}
	n := 0
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		n++
		if n == 5 {
			if !strings.Contains(modeResult(req.Messages, "r3"), "no_progress") || !strings.Contains(modeResult(req.Messages, "r4"), "saved") {
				t.Error("missing paired history on Resume")
			}
		}
		if n >= 6 {
			if !strings.Contains(modeResult(req.Messages, "r5"), "saved") {
				t.Error("new user request did not reset evidence")
			}
			return modeCalls()
		}
		return modeCalls(namedModeCall(fmt.Sprintf("r%d", n), "program", `{"script":"emit(call(\"read\",{\"path\":\"a\"}))"}`))
	})
	live := modeLive(t, root, provider, engine.WithLiveSink(sink))
	if err := live.RunTurn(t.Context(), "read a"); err != nil {
		t.Fatal(err)
	}
	if n != 4 || len(sink.ended) != 1 {
		t.Fatalf("got %d model calls, %d endings", n, len(sink.ended))
	}
	if msg := sink.ended[0].Error; !strings.Contains(msg, "Resume") || !strings.Contains(msg, "no_progress") {
		t.Fatalf("missing pause action: %s", msg)
	}
	if err := live.RunTurn(t.Context(), "Resume"); err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("model calls after Resume: %d", n)
	}
}
