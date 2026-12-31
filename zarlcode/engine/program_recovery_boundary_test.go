package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestProgramRecoveryDoesNotExposeNeverEmittedValues(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const (
		session     = "recovery-boundary-session"
		failedID    = "failed-read"
		nestedID    = failedID + "/0"
		canary      = "MF04-never-emitted-canary"
		emittedTail = "MF04-emitted-tail"
		stop        = "fixture stopped after successful nested read"
	)
	ctx := engine.WithToolOutputSession(t.Context(), session)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte(strings.Repeat(canary, 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.SaveSession(ctx, db.SessionRecord{ID: session, Workspace: root}); err != nil {
		t.Fatal(err)
	}
	settings := engine.NewSettings(store, nil, nil, root)
	setMCPSetting(t, settings, prefs.KeyProgramOutputRecovery, "on")
	setMCPSetting(t, settings, prefs.KeyDecomposeJudge, "off")

	programCall := func(id, script string) llm.ToolCall {
		return namedModeCall(id, program.ToolName.String(), fmt.Sprintf(`{"script":%q}`, script))
	}
	readOutput := func(id, receipt string, offset int) llm.ToolCall {
		return namedModeCall(id, program.ToolNameOutputRead.String(), fmt.Sprintf(`{"receipt":%q,"offset":%d,"limit":64}`, receipt, offset))
	}

	// Keep both readers and their positive controls in the failing program's task.
	var step int
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		step++
		result := func(id string) string { return modeResult(req.Messages, id) }
		switch step {
		case 1:
			return modeCalls(programCall(failedID, fmt.Sprintf(`value = call("read", {"path": "fixture.txt"})
if not value["ok"] or len(value["data"]) <= 2048 or not value["data"].endswith("-canary\n"):
    fail("fixture read did not return its payload")
fail(%q)`, stop)))
		case 2:
			if got := result(failedID); !strings.Contains(got, stop) || strings.Contains(got, canary) || strings.Contains(got, "result_get(handle=") || strings.Contains(got, "receipt=") {
				t.Errorf("late failure disclosed payload or recovery reference, or did not reach the intended failure: %.300q", got)
			}
			// A nested tool call ID must not serve as a recovery capability.
			return modeCalls(programCall("denied-result", fmt.Sprintf(`emit(result_get(handle=%q))`, nestedID)))
		case 3:
			if got := result("denied-result"); !strings.Contains(got, `"ok":false`) || !strings.Contains(got, "result unavailable") || strings.Contains(got, `"content"`) || strings.Contains(got, canary) {
				t.Errorf("result_get for nested call = %.300q, want unavailable without content", got)
			}
			return modeCalls(readOutput("denied-output", nestedID, 0))
		case 4:
			if got := result("denied-output"); !strings.Contains(got, "output unavailable") || strings.Contains(got, `"content"`) || strings.Contains(got, canary) {
				t.Errorf("program_output_read for nested call = %.300q, want unavailable without content", got)
			}
			return modeCalls(programCall("durable-emit", fmt.Sprintf(`emit("x" * 2048 + %q)`, emittedTail)))
		case 5:
			preview := result("durable-emit")
			_, after, found := strings.Cut(preview, `result_get(handle="`)
			handle, _, closed := strings.Cut(after, `"`)
			if !found || !closed || handle == "" || strings.Contains(preview, emittedTail) || strings.Contains(preview, canary) {
				t.Errorf("durable emission preview = %.300q, want a handle without the tail", preview)
				return modeCalls()
			}
			return modeCalls(programCall("durable-page", fmt.Sprintf(`emit(result_get(handle=%q, offset=2048)["data"]["content"])`, handle)))
		case 6:
			if got := result("durable-page"); got != emittedTail {
				t.Errorf("result_get emitted tail = %.300q, want %q", got, emittedTail)
			}
			return modeCalls(programCall("overflow-emit", fmt.Sprintf(`emit("y" * 70000 + %q)`, emittedTail)))
		case 7:
			receipt := recoveryReceipt(t, result("overflow-emit"))
			return modeCalls(readOutput("overflow-page", receipt, 70001))
		case 8:
			var page program.OutputPage
			got := result("overflow-page")
			if err := json.Unmarshal([]byte(got), &page); err != nil || !page.Done || page.Content != emittedTail+`"` {
				t.Errorf("program_output_read emitted tail = %.300q, want final page with %q (decode: %v)", got, emittedTail, err)
			}
			return modeCalls()
		default:
			t.Errorf("unexpected provider step %d", step)
			return modeCalls()
		}
	})
	live := modeLive(t, root, provider, engine.WithSettings(settings), engine.WithToolOutputSink(&engine.ToolOutputSink{Store: store}),
		engine.WithDurableProgramResults(func(context.Context) (string, error) { return "fixture-v1", nil }))
	live.SetPlanMode(false)
	if err := live.RunTurn(ctx, "Exercise the offline recovery boundary fixture."); err != nil {
		t.Fatal(err)
	}
	if step != 8 {
		t.Fatalf("provider steps = %d, want 8", step)
	}
}
