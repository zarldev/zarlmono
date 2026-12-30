package engine_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/options"
)

// All tasks deliberately reuse provider call IDs. Only the execution IDs can
// match recorded occurrences to terminal events without losing a sibling.
type captureEvent struct {
	task, call, name, parent, parentCall string
	sequence                             int
	kind                                 tools.Kind
}

type captureObserver struct {
	liveRecordingSink
	mu     sync.Mutex
	starts []runner.ConversationStarted
	events map[string]captureEvent
	t      *testing.T
}

func (o *captureObserver) OnConversationStarted(_ context.Context, e runner.ConversationStarted) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.starts = append(o.starts, e)
}

func (o *captureObserver) OnToolCompleted(_ context.Context, e runner.ToolCompleted) {
	o.record(e.ExecutionID, captureEvent{string(e.TaskID), e.ToolID, e.ToolName, e.ParentExecutionID, e.ParentToolID, e.Sequence, tools.Kinds.UNKNOWN})
}

func (o *captureObserver) OnToolFailed(_ context.Context, e runner.ToolFailed) {
	if e.ToolName == "program" && !strings.Contains(e.Error, "invalid escape") {
		o.t.Errorf("unexpected program failure: %s", e.Error)
	}
	o.record(e.ExecutionID, captureEvent{string(e.TaskID), e.ToolID, e.ToolName, e.ParentExecutionID, e.ParentToolID, e.Sequence, e.Kind})
}

func (o *captureObserver) record(id string, e captureEvent) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, seen := o.events[id]; seen || id == "" || e.task == "" {
		o.t.Errorf("missing or repeated execution identity: %q %+v", id, e)
	}
	o.events[id] = e
}

func TestDelegatedCapture(t *testing.T) {
	for _, route := range []string{"borrowed", "mode-target", "profile"} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/sink=%t", route, enabled), func(t *testing.T) {
				testDelegatedCapture(t, route, enabled, false)
			})
		}
	}
	t.Run("simultaneous children joined on cancellation", func(t *testing.T) {
		testDelegatedCapture(t, "mode-target", true, true)
	})
}

func testDelegatedCapture(t *testing.T, route string, enabled, cancelChildren bool) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	marker := strings.Repeat("capture-marker-", 120)
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, key := range []string{"owner", "other"} {
		if err := store.SaveSession(ctx, db.SessionRecord{ID: key, Workspace: root}); err != nil {
			t.Fatal(err)
		}
	}
	settings := engine.NewSettings(store, nil, nil, root)
	agent, model, fallback := "", prefs.ActiveModelTarget, "error"
	switch route {
	case "borrowed":
		agent, fallback = "missing-capture-fixture", "parent"
	case "mode-target":
		model = "capture-child"
	case "profile":
		agent = "capture-profile"
		dir := filepath.Join(root, ".zarlcode", "agents")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		const profile = "---\nname: capture-profile\ndescription: Capture fixture\nmode: explore\n---\nRead the fixture.\n"
		if err := os.WriteFile(filepath.Join(dir, agent+".md"), []byte(profile), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range map[string]string{
		prefs.KeySpawnFallback: fallback, prefs.KeySpawnDefaultExploreProvider: prefs.ActiveModelTarget,
		prefs.KeySpawnDefaultExploreModel: model, prefs.KeySpawnDefaultVerifyProvider: prefs.ActiveModelTarget,
		prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget, prefs.KeyCompactProvider: prefs.ActiveModelTarget,
		prefs.KeyDecomposeJudge: "off", prefs.KeyProgrammaticTools: "on",
	} {
		setMCPSetting(t, settings, key, value)
	}
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	var mu sync.Mutex
	requests := make(map[taskscope.ID]int)
	joined := make(chan struct{}, 2)
	ready := make(chan struct{}, 2)
	provider := modeProvider(func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
		id := taskscope.IDFrom(ctx)
		mu.Lock()
		requests[id]++
		n := requests[id]
		mu.Unlock()
		child := taskscope.DepthFrom(ctx) != 0
		switch n {
		case 1:
			return modeCalls(namedModeCall("bad", "program", `{"script":"emit('\\d+')"}`))
		case 2:
			return modeCalls(namedModeCall("good", "program", `{"script":"emit(call('read', {'path':'fixture.txt'}))"}`))
		}
		if child {
			if !strings.Contains(modeResult(req.Messages, "good"), marker) {
				t.Error("child output replaced with a handle or lost")
			}
			if cancelChildren {
				return func(yield func(llm.CompletionChunk, error) bool) {
					ready <- struct{}{}
					<-ctx.Done()
					joined <- struct{}{}
					yield(llm.CompletionChunk{}, ctx.Err())
				}
			}
			return modeCalls()
		}
		switch n {
		case 3:
			spawn := func(task string) llm.ToolCall {
				return namedModeCall(task, "agent_spawn", fmt.Sprintf(`{"agent":%q,"mode":"explore","prompt":%q}`, agent, task))
			}
			if cancelChildren {
				return modeCalls(spawn("one"), spawn("two"))
			}
			return modeCalls(spawn("one"))
		case 4:
			if cancelChildren {
				return func(yield func(llm.CompletionChunk, error) bool) {
					for range 2 {
						select {
						case <-ready:
						case <-ctx.Done():
							yield(llm.CompletionChunk{}, ctx.Err())
							return
						}
					}
					cancel()
					yield(llm.CompletionChunk{}, ctx.Err())
				}
			}
			return modeCalls(namedModeCall("wait", "agent_await", `{"timeout_seconds":5}`))
		}
		return modeCalls()
	})
	observer := &captureObserver{events: make(map[string]captureEvent), t: t}
	opts := []options.Option[engine.LiveRunner]{engine.WithSettings(settings), engine.WithLiveSink(observer)}
	if enabled {
		opts = append(opts, engine.WithToolOutputSink(&engine.ToolOutputSink{Store: store, SessionID: func() string { return "other" }}),
			engine.WithDurableProgramResults(func(context.Context) (string, error) { return "fixture", nil }))
	}
	live := engine.NewLiveRunner(provider, ws, "fixture", opts...)
	live.SetPlanMode(false)
	live.SetLimits(0, 10, 5, 1)
	runErr := live.RunTurn(engine.WithToolOutputSession(ctx, "owner"), "Run two programs and delegate the same checks.")
	if err := live.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Only the root's large successful emission can issue a durable handle.
	// The child can still see result_get for memory-only recovery.
	if issued, _ := live.ProgramResultSavings(); enabled && issued != 1 || !enabled && issued != 0 {
		t.Errorf("durable handles=%d, sink=%t", issued, enabled)
	}
	atClose, err := store.ListToolOutputHistory(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := live.RunTurn(engine.WithToolOutputSession(t.Context(), "owner"), "after close"); err == nil {
		t.Fatal("accepted a turn after close")
	}
	if cancelChildren {
		if ctx.Err() != context.Canceled || len(joined) != 2 {
			t.Fatalf("cancel: %v, run: %v, joined: %d", ctx.Err(), runErr, len(joined))
		}
	} else if runErr != nil {
		t.Fatal(runErr)
	}
	history, err := store.ListToolOutputHistory(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != len(atClose) {
		t.Fatalf("writes after close: %d -> %d", len(atClose), len(history))
	}
	if other, err := store.ListToolOutputHistory(t.Context(), "other"); err != nil || len(other) != 0 {
		t.Fatalf("output escaped turn binding: rows=%d, err=%v", len(other), err)
	}
	observer.check(t, route, enabled, cancelChildren, history)
}

func (o *captureObserver) check(t *testing.T, route string, enabled, cancelChildren bool, history []db.ToolOutputHistory) {
	t.Helper()
	want := 2
	if cancelChildren {
		want++
	}
	seen := make(map[string]bool)
	for _, row := range history {
		e, ok := o.events[row.ExecutionID]
		if !enabled || !ok || seen[row.ExecutionID] || row.SessionID != "owner" || row.TaskID != e.task ||
			row.ToolName != e.name || row.ToolCallID != e.call || row.ParentExecutionID != e.parent ||
			row.ParentToolCallID != e.parentCall || row.Sequence != e.sequence || row.Kind != e.kind {
			t.Fatalf("unexpected or duplicate history row: task=%s call=%s execution=%s event=%+v", row.TaskID, row.ToolCallID, row.ExecutionID, e)
		}
		seen[row.ExecutionID] = true
		if e.call == "bad" {
			if row.Success || row.Kind != tools.Kinds.VALIDATION || !strings.Contains(row.Error, "invalid escape") {
				t.Fatalf("lost validation error: %v %q", row.Kind, row.Error)
			}
		} else if e.name == "read" || e.name == "program" {
			if !row.Success || row.Error != "" || !strings.Contains(row.Output, "capture-marker-") {
				t.Fatalf("missing successful payload for %s", e.call)
			}
		}
	}
	tasks := make(map[string]bool)
	for _, start := range o.starts {
		task := string(start.TaskID)
		if task == "" || tasks[task] {
			t.Fatalf("missing or repeated task %q", task)
		}
		tasks[task] = true
		if start.Depth != 0 {
			if start.Depth != 1 || o.events[start.ParentExecutionID].name != "agent_spawn" ||
				route == "profile" && start.AgentName != "capture-profile" || route == "mode-target" && start.Model != "capture-child" {
				t.Fatalf("wrong child route: depth=%d model=%q agent=%q", start.Depth, start.Model, start.AgentName)
			}
		}
		var count, recorded int
		calls := make(map[string]bool)
		for id, event := range o.events {
			if event.task != task || event.name != "read" && event.name != "program" {
				continue
			}
			if calls[event.call] {
				t.Fatalf("duplicate terminal event in task %s for %s", task, event.call)
			}
			calls[event.call] = true
			if event.name == "read" && (o.events[event.parent].call != "good" || o.events[event.parent].task != task || event.sequence != 0) {
				t.Fatalf("wrong nested identity: %+v", event)
			}
			count++
			if seen[id] {
				recorded++
			}
		}
		t.Logf("depth=%d events=%d history=%d", start.Depth, count, recorded)
		if count != 3 || !calls["bad"] || !calls["good"] || !calls["good/0"] || enabled && recorded != count {
			t.Errorf("task %s: events=%d history=%d sink=%t", task, count, recorded, enabled)
		}
	}
	if len(tasks) != want {
		t.Errorf("started %d tasks, want %d", len(tasks), want)
	}
}
