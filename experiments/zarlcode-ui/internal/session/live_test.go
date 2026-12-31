package session_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestMain(m *testing.M) { sandbox.ExecShim(); os.Exit(m.Run()) }

func until(t *testing.T, th *session.Thread, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for !ready() {
		th.Poll()
		if time.Now().After(deadline) || !th.Busy() && !ready() {
			if id := th.LatestCall(); id > 0 {
				t.Logf("last tool: %+v", th.Tool(id))
			}
			t.Fatal("missing live update", th.Status())
		}
		runtime.Gosched()
	}
}

func TestLiveBash(t *testing.T) {
	for _, mode := range []string{"direct", "program"} {
		t.Run(mode, func(t *testing.T) {
			var th session.Thread
			command := `printf 'before-exit\n'; while [ ! -f release ]; do sleep .05; done; printf 'late-stderr\n' >&2; exit 7`
			args, _ := json.Marshal(map[string]any{"command": command, "timeout_seconds": 10})
			fn := llm.ToolCallFunction{Name: "bash", Arguments: string(args)}
			if mode == "program" {
				script, _ := json.Marshal(map[string]string{"script": "emit(call('bash', " + string(args) + "))"})
				fn = llm.ToolCallFunction{Name: "program", Arguments: string(script)}
			}
			n := 0
			config := setup(t, func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
				n++
				return func(yield func(llm.CompletionChunk, error) bool) {
					if n == 1 {
						yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "bash-probe", Type: "function", Function: fn}}}, nil)
						return
					}
					yield(llm.CompletionChunk{Content: "finished"}, nil)
				}
			})
			t.Cleanup(th.Close)
			prepare := config.Prepare
			config.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
				s, target, err := prepare(ctx, root)
				if err != nil {
					return nil, target, err
				}
				if mode == "program" {
					err = s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyProgramForegroundBash, "on")
				} else {
					err = s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyProgrammaticTools, "off")
				}
				return s, target, err
			}
			th.Send(t.Context(), config, "Run the diagnostic command")
			until(t, &th, func() bool {
				id := th.LatestCall()
				if id == 0 {
					return false
				}
				call := th.Tool(id)
				if call.Name != "bash" || call.Done {
					return false
				}
				// v0.27.0 publishes nested starts and final results, but only
				// direct Bash calls emit live output before the command exits.
				if mode == "program" {
					return call.Parent != "" && call.Output == ""
				}
				return strings.Contains(call.Output, "before-exit")
			})
			id := th.LatestCall()
			if err := os.WriteFile(filepath.Join(config.Root, "release"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			settle(t, &th)
			call := th.Tool(id)
			if !call.Done || !strings.Contains(call.Input, "printf") || strings.Count(call.Output, "before-exit") != 1 || !strings.Contains(call.Output, "late-stderr") || !strings.Contains(call.Output+call.Exit, "7") {
				t.Fatalf("settled bash: %+v", call)
			}
		})
	}
}

func TestQueuedFollowUp(t *testing.T) {
	var th session.Thread
	var seen [][]string
	finish := make(chan struct{})
	config := setup(t, func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
		var inputs []string
		for _, m := range req.Messages {
			if m.Role == llm.RoleUser {
				inputs = append(inputs, m.Content)
			}
		}
		seen = append(seen, inputs)
		return func(yield func(llm.CompletionChunk, error) bool) {
			yield(llm.CompletionChunk{Content: "first delta"}, nil)
			select {
			case <-finish:
			case <-ctx.Done():
				return
			}
			yield(llm.CompletionChunk{Content: " last delta"}, nil)
		}
	})
	t.Cleanup(th.Close)
	th.Send(t.Context(), config, "first prompt")
	until(t, &th, func() bool { return th.Reply() != "" })
	first, second := th.Queue("draft one"), th.Queue("remove me")
	if first == 0 || second == 0 || !th.EditQueued(first, "unique follow-up") || !th.RemoveQueued(second) || len(th.Queued()) != 1 {
		t.Fatal("queue controls")
	}
	close(finish)
	settle(t, &th)
	if th.Promote(t.Context(), config) {
		settle(t, &th)
	}
	if len(seen) != 2 || strings.Count(strings.Join(seen[1], " "), "unique follow-up") != 1 || len(th.Queued()) != 0 || th.Promote(t.Context(), config) {
		t.Fatalf("wrong admission: %#v", seen)
	}
	count := 0
	for i := range th.Len() {
		who, text := th.Message(i)
		if who == "you" && text == "unique follow-up" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("visible admissions=%d", count)
	}
}

func TestManagedBashTail(t *testing.T) {
	var th session.Thread
	calls := 0
	cfg := setup(t, func(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
		calls++
		return func(yield func(llm.CompletionChunk, error) bool) {
			if calls == 1 {
				yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "background", Type: "function", Function: llm.ToolCallFunction{Name: "bash", Arguments: `{"command":"echo out-marker; echo err-marker >&2; exit 9","background":true}`}}}}, nil)
				return
			}
			yield(llm.CompletionChunk{Content: "started"}, nil)
		}
	})
	t.Cleanup(th.Close)
	th.Send(t.Context(), cfg, "Run this command in the background")
	settle(t, &th)
	if th.LatestCall() == 0 {
		t.Fatal("no bash call")
	}
	call := th.Tool(th.LatestCall())
	if call.Process == "" {
		t.Fatalf("missing process ID: %+v", call)
	}
	var tail session.ProcessTail
	deadline := time.Now().Add(4 * time.Second)
	for {
		body, status, active := tail.Read(&th, call.Process)
		if !active {
			if status != "exit 9" || strings.Count(body, "out-marker") != 1 || strings.Count(body, "err-marker") != 1 {
				t.Fatalf("%s %q", status, body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("process did not exit")
		}
		runtime.Gosched()
	}
}
