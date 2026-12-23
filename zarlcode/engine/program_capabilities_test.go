package engine_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/hitl"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestLiveDurableProgramResult(t *testing.T) {
	ctx := engine.WithToolOutputSession(t.Context(), "session")
	root := t.TempDir()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.SaveSession(ctx, db.SessionRecord{ID: "session", Workspace: root}); err != nil {
		t.Fatal(err)
	}
	var requests int
	var page, preview string
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		requests++
		switch requests {
		case 1:
			return modeCalls(namedModeCall("emit", "program", `{"script":"emit('x' * 2048 + 'tail')"}`))
		case 2:
			preview = modeResult(req.Messages, "emit")
			_, raw, ok := strings.Cut(preview, `result_get(handle="`)
			if !ok {
				return modeCalls()
			}
			handle, _, _ := strings.Cut(raw, `"`)
			return modeCalls(namedModeCall("page", "program", fmt.Sprintf(`{"script":"emit(result_get('%s')['data']['content'])"}`, handle)))
		default:
			page = modeResult(req.Messages, "page")
			return modeCalls()
		}
	})
	live := modeLive(t, root, provider, engine.WithToolOutputSink(&engine.ToolOutputSink{Store: store}), engine.WithDurableProgramResults(func(context.Context) (string, error) { return "fixture-v1", nil }))
	live.SetPlanMode(false)
	if err := live.RunTurn(ctx, "read and recover"); err != nil {
		t.Fatal(err)
	}
	if page != strings.Repeat("x", 2048)+"tail" || len(preview) > 512 || strings.Contains(preview, "tail") {
		t.Fatalf("requests=%d preview=%d page=%.120q", requests, len(preview), page)
	}
	if n, saved := live.ProgramResultSavings(); n != 1 || saved != uint64(2052-len(preview)) {
		t.Fatalf("handles=%d saved=%d", n, saved)
	}
	rows, err := store.ListToolOutputHistory(ctx, "session")
	if err != nil {
		t.Fatal(err)
	}
	var captures int
	for _, row := range rows {
		if row.ToolCallID == "emit" {
			captures++
			if !strings.Contains(row.Output, `"stats"`) || !strings.Contains(row.Output, "tail") {
				t.Fatal("lost original audit envelope")
			}
		}
	}
	if captures != 1 {
		t.Fatalf("captured %d times", captures)
	}
}

func TestLiveGuardedForegroundProgram(t *testing.T) {
	for _, tc := range []struct {
		name, script  string
		plan, allowed bool
	}{
		{"native", `emit(bash('printf marker')['ok'])`, false, true},
		{"call", `emit(call('bash',{'command':'printf marker'})['ok'])`, false, true},
		{"plan", `emit(bash('printf marker')['ok'])`, true, false},
		{"explicit background", `emit(call('bash',{'command':'printf marker','background':True})['ok'])`, false, false},
		{"automatic background", `emit(bash('watch true')['ok'])`, false, false},
		{"asynchronous shell", `emit(bash('printf marker &')['ok'])`, false, false},
		{"quoted ampersand", `emit(bash('printf \"a&b\"')['ok'])`, false, true},
		{"batch", `emit(call_many([{'name':'bash','args':{'command':'printf marker'}}])[0]['ok'])`, false, true},
		{"batch in plan", `emit(call_many([{'name':'bash','args':{'command':'printf marker'}}])[0]['ok'])`, true, false},
		{"batch background", `emit(call_many([{'name':'bash','args':{'command':'printf marker','background':True}}])[0]['ok'])`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var result string
			var called bool
			provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
				if !called {
					called = true
					return modeCalls(namedModeCall("shell", "program", fmt.Sprintf(`{"script":%q}`, tc.script)))
				}
				result = modeResult(req.Messages, "shell")
				return modeCalls()
			})
			live := modeLive(t, t.TempDir(), provider, engine.WithProgramForegroundBash())
			live.SetPlanMode(tc.plan)
			if err := live.RunTurn(t.Context(), "report foreground status"); err != nil {
				t.Fatal(err)
			}
			if result == "" || (result == "true") != tc.allowed {
				t.Fatalf("result %.200q", result)
			}
			if len(live.Inspect(t.Context()).Processes) != 0 {
				t.Fatal("unexpected managed process")
			}
		})
	}
}

func TestProgramOuterApprovalDenialPrecedesInterpretation(t *testing.T) {
	var requests int
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		requests++
		if requests == 1 {
			return modeCalls(namedModeCall("program", "program", `{"script":"emit('must not run')"}`))
		}
		if result := modeResult(req.Messages, "program"); !strings.Contains(result, "permission") {
			t.Errorf("program result=%q, want approval denial", result)
		}
		return modeCalls()
	})
	approve := hitl.PolicyFunc(func(_ context.Context, req hitl.Request) (hitl.Review, bool, error) {
		return hitl.Review{RequestID: req.ID, Decision: hitl.DecisionDeny}, true, nil
	})
	live := modeLive(t, t.TempDir(), provider, engine.WithApprovalPolicy(approve))
	if err := live.RunTurn(t.Context(), "run the program"); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("provider requests=%d, want initial call plus denial result", requests)
	}
}
