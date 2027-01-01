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
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

type provider func(context.Context, llm.CompletionRequest) llm.CompletionStream

func (p provider) Name() string { return "fixture" }
func (p provider) Complete(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
	return p(ctx, req)
}

func setup(t *testing.T, client provider) session.Launch {
	t.Helper()
	return setupAt(t, t.TempDir(), client)
}

func setupAt(t *testing.T, root string, client provider) session.Launch {
	t.Helper()
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s := engine.NewSettings(store, nil, nil, root)
	for _, key := range []string{prefs.KeyPlanFirst, prefs.KeyEnableWeb, prefs.KeyEnableMCP, prefs.KeyEnableComputer, prefs.KeyDecomposeJudge, prefs.KeySpawnEnabled} {
		if err := s.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, "off"); err != nil {
			t.Fatal(err)
		}
	}
	return session.Launch{Root: root, Prepare: func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error) {
		return s, engine.TargetUpdate{Provider: client, Spec: engine.ProviderSpec{Name: "fixture", Model: "fixture"}, Window: 128000}, nil
	}}
}

func settle(t *testing.T, thread *session.Thread) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for thread.Busy() {
		thread.Poll()
		if time.Now().After(deadline) {
			t.Fatal("turn did not settle", thread.Status())
		}
		runtime.Gosched()
	}
}

// Only the model is scripted. Tool selection, dispatch, results and follow-up
// context go through the production zarlcode engine.
func TestLiveReadAndFollowUp(t *testing.T) {
	t.Run("direct", func(t *testing.T) { checkRead(t, false) })
	t.Run("program", func(t *testing.T) { checkRead(t, true) })
}

func checkRead(t *testing.T, program bool) {
	t.Helper()
	call := llm.ToolCallFunction{Name: "read", Arguments: `{"path":"sample.txt"}`}
	if program {
		call = llm.ToolCallFunction{Name: "program", Arguments: `{"script":"emit(call('read', {'path':'sample.txt'}))"}`}
	}
	var th session.Thread
	var requests []llm.CompletionRequest
	config := setup(t, func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		requests = append(requests, req)
		return func(yield func(llm.CompletionChunk, error) bool) {
			if len(requests) == 1 {
				yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "fixture-call", Type: "function", Function: call}}}, nil)
				return
			}
			yield(llm.CompletionChunk{Content: "answer"}, nil)
		}
	})
	t.Cleanup(th.Close)
	// Exercise both supported exposure modes in the temporary fixture only.
	prepare := config.Prepare
	config.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		s, target, err := prepare(ctx, root)
		if err != nil {
			return nil, target, err
		}
		value := "off"
		if program {
			value = "on"
		}
		return s, target, s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyProgrammaticTools, value)
	}
	if err := os.WriteFile(filepath.Join(config.Root, "sample.txt"), []byte("unique-file-marker"), 0600); err != nil {
		t.Fatal(err)
	}
	if !th.Send(t.Context(), config, "Read sample.txt") || th.Send(t.Context(), config, "duplicate") {
		t.Fatal("turn admission")
	}
	settle(t, &th)
	if len(requests) != 2 || th.Status() != "ready" {
		t.Fatalf("requests=%d status=%s", len(requests), th.Status())
	}
	if len(requests[0].Tools) == 0 {
		t.Fatal("missing harness tool roster")
	}
	last := requests[1].Messages[len(requests[1].Messages)-1]
	if last.Role != llm.RoleTool || !strings.Contains(last.Content, "unique-file-marker") {
		t.Fatalf("missing read result: %.230s", last.Content)
	}
	// A completed call stays on its original row, rather than adding a second result row.
	id := th.CallAt(1)
	if id == 0 {
		t.Fatal("missing tool occurrence")
	}
	if tool := th.Tool(id); !tool.Done || tool.Failure != "" || !strings.Contains(tool.Output, "unique-file-marker") || !strings.Contains(tool.Input, "sample.txt") {
		t.Fatalf("wrong inspector data: %+v", tool)
	}
	th.Send(t.Context(), config, "What was the previous result?")
	settle(t, &th)
	found := false
	for _, m := range requests[len(requests)-1].Messages {
		if m.Role == llm.RoleTool && strings.Contains(m.Content, "unique-file-marker") {
			found = true
		}
	}
	if !found {
		t.Fatal("lost engine context")
	}
}

func TestWorkspaceWrite(t *testing.T) {
	var th session.Thread
	calls := 0
	config := setup(t, func(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
		calls++
		return func(yield func(llm.CompletionChunk, error) bool) {
			if calls == 1 || calls == 3 {
				args := `{"path":"created.txt","content":"expected"}`
				if calls == 3 {
					args = `{"path":"other.txt","content":"another"}`
				}
				yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "create", Type: "function", Function: llm.ToolCallFunction{Name: "write", Arguments: args}}}}, nil)
				return
			}
			yield(llm.CompletionChunk{Content: "finished"}, nil)
		}
	})
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	config.Store = store
	t.Cleanup(th.Close)
	if !th.Send(t.Context(), config, "Create created.txt with expected as its content") {
		t.Fatal("turn not admitted")
	}
	settle(t, &th)
	write := th.Tool(th.LatestCall())
	if change := th.ChangeAt(write.ChangeMessage); change.Path != "created.txt" || change.File != "expected" || !strings.Contains(change.Diff, "+expected") {
		t.Fatalf("write missing its diff: call=%+v change=%+v", write, change)
	}
	data, err := os.ReadFile(filepath.Join(config.Root, "created.txt"))
	if err != nil || string(data) != "expected" {
		t.Fatalf("workspace write: %q, %v", data, err)
	}
	row, err := store.GetSession(t.Context(), th.SavedID())
	if err != nil {
		t.Fatal(err)
	}
	var diffs map[string]string
	if err := json.Unmarshal(row.DiffBodiesJSON, &diffs); err != nil {
		t.Fatal(err)
	}
	if row.ChangedFileCount != 1 || len(diffs) != 1 || !strings.Contains(diffs["created.txt"], "expected") {
		t.Fatalf("saved diff count=%d bodies=%v", row.ChangedFileCount, diffs)
	}
	sourceID := th.SavedID()
	before, err := store.GetSessionResumeState(t.Context(), sourceID)
	if err != nil {
		t.Fatal(err)
	}
	th.Close()
	resumed, draft, err := session.Resume(t.Context(), config, sourceID)
	if err != nil || draft != "" {
		t.Fatalf("resume saved diff history: draft=%q err=%v", draft, err)
	}
	th = resumed
	if !th.Send(t.Context(), config, "Create other.txt") {
		t.Fatal("follow-up not admitted")
	}
	settle(t, &th)
	row, err = store.GetSession(t.Context(), th.SavedID())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(row.DiffBodiesJSON, &diffs); err != nil {
		t.Fatal(err)
	}
	if row.ChangedFileCount != 2 || len(diffs) != 2 || !strings.Contains(diffs["created.txt"], "expected") || !strings.Contains(diffs["other.txt"], "another") {
		t.Fatalf("follow-up diff count=%d bodies=%v", row.ChangedFileCount, diffs)
	}
	after, err := store.GetSessionResumeState(t.Context(), sourceID)
	if err != nil || after.ContentVersion != before.ContentVersion || after.Session.ChangedFileCount != 1 {
		t.Fatalf("resumed source changed: %v", err)
	}
}

func TestStopAndClose(t *testing.T) {
	var th session.Thread
	config := setup(t, func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			for range 512 {
				if !yield(llm.CompletionChunk{Content: "x"}, nil) {
					return
				}
			}
			<-ctx.Done()
			yield(llm.CompletionChunk{}, ctx.Err())
		}
	})
	t.Cleanup(th.Close)
	for _, action := range []string{"stop", "close"} {
		th.Send(t.Context(), config, "stream")
		deadline := time.Now().Add(4 * time.Second)
		for th.Reply() == "" {
			th.Poll()
			if time.Now().After(deadline) {
				t.Fatal("missing stream", th.Status())
			}
			runtime.Gosched()
		}
		if action == "stop" {
			th.Stop()
			settle(t, &th)
			if th.Status() != "stopped" {
				t.Fatal(th.Status())
			}
		} else {
			th.Close()
		}
		if th.Busy() {
			t.Fatal("worker active after", action)
		}
	}
}
