package session_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestUsageCountsRootAndChildAttemptsOnce(t *testing.T) {
	var roots, children atomic.Int32
	launch := setup(t, func(ctx context.Context, _ llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			if taskscope.DepthFrom(ctx) > 0 {
				children.Add(1)
				yield(llm.CompletionChunk{Content: "child result", UsageReported: true, Usage: llm.Usage{PromptTokens: 711, CompletionTokens: 29, TotalTokens: 740, CachedTokens: 30}}, nil)
				return
			}
			switch roots.Add(1) {
			case 1:
				// The later snapshot replaces rather than adds to this chunk.
				yield(llm.CompletionChunk{UsageReported: true, Usage: llm.Usage{PromptTokens: 100}}, nil)
				yield(llm.CompletionChunk{UsageReported: true, Usage: llm.Usage{PromptTokens: 900_000, CompletionTokens: 45, TotalTokens: 900_045, CachedTokens: 20}, ToolCalls: []llm.ToolCall{{
					ID: "spawn-for-usage", Type: "function", Function: llm.ToolCallFunction{Name: "agent_spawn", Arguments: `{"prompt":"find evidence","mode":"explore"}`},
				}}}, nil)
			case 2:
				yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "await-usage-child", Type: "function", Function: llm.ToolCallFunction{Name: "agent_await", Arguments: `{"timeout_seconds":5}`}}}}, nil)
			case 3:
				yield(llm.CompletionChunk{Content: "root reply without usage"}, nil)
			default:
				yield(llm.CompletionChunk{Content: "explicit zero", UsageReported: true}, nil)
			}
		}
	})
	prepare := launch.Prepare
	launch.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		s, target, err := prepare(ctx, root)
		if err != nil {
			return s, target, err
		}
		for key, value := range map[string]string{
			prefs.KeySpawnEnabled: "on", prefs.KeySpawnMaxDepth: "2", prefs.KeyProgrammaticTools: "off",
			prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
			prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
			prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
		} {
			if err := s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, key, value); err != nil {
				return s, target, err
			}
		}
		return s, target, nil
	}
	launch.Store = openUsageStore(t, filepath.Join(t.TempDir(), "children.db"))
	var thread session.Thread
	t.Cleanup(thread.Close)
	if got := thread.Usage(); got != (session.Usage{}) {
		t.Fatalf("empty thread = %+v", got)
	}
	sendRenameFixtureTurn(t, &thread, launch, "delegate a small task")
	got := thread.Usage()
	if children.Load() != 1 || got.Total != 900_785 || got.Input != 900_711 || got.Output != 74 || got.Cached != 50 || !got.Reported || !got.Partial || got.HistoryMissing {
		t.Fatalf("root + child usage = %+v (children %d)", got, children.Load())
	}
	if !got.ContextKnown || !got.Estimated || got.Window != 128000 || got.ContextUsed <= 0 || got.ContextUsed > got.Window {
		t.Fatalf("working history is independent of huge provider totals: %+v", got)
	}
	sendRenameFixtureTurn(t, &thread, launch, "follow up with a second turn")
	if next := thread.Usage(); next.Total != got.Total || !next.Reported || !next.Partial || !next.ContextKnown {
		t.Fatalf("explicit zero follow-up = %+v, previous = %+v", next, got)
	}
	saved := decodeSavedUsage(t, renameFixtureState(t, launch, thread.SavedID()).Session)
	if saved.Turns != 2 || saved.NestedCompleted != 1 || saved.InParent != 900_000 || saved.In != got.Input || saved.Out != got.Output {
		t.Fatalf("incorrect parent or child rollup: %+v", saved)
	}
	reopened := resumeAccounting(t, launch, thread.SavedID()).Usage()
	if reopened.Total != got.Total || reopened.Cached != got.Cached || !reopened.Partial || reopened.ContextKnown {
		t.Fatalf("reopened delegation usage = %+v", reopened)
	}
}

func TestUsageRetryAndTerminalNotices(t *testing.T) {
	var calls atomic.Int32
	releaseRetry := make(chan struct{})
	launch := setup(t, func(ctx context.Context, _ llm.CompletionRequest) llm.CompletionStream {
		call := calls.Add(1)
		return func(yield func(llm.CompletionChunk, error) bool) {
			switch call {
			case 1:
				yield(llm.CompletionChunk{UsageReported: true, Usage: llm.Usage{PromptTokens: 8, TotalTokens: 8}}, nil)
				yield(llm.CompletionChunk{}, &llm.RateLimitError{Message: "secret provider body", Retryable: true, RetryAfter: time.Millisecond})
			case 2:
				select {
				case <-releaseRetry:
					yield(llm.CompletionChunk{Content: "recovered", UsageReported: true}, nil)
				case <-ctx.Done():
				}
			default:
				yield(llm.CompletionChunk{}, &llm.RateLimitError{Message: "secret quota body", Permanent: true})
			}
		}
	})
	launch.Store = openUsageStore(t, filepath.Join(t.TempDir(), "retry.db"))
	var thread session.Thread
	t.Cleanup(thread.Close)
	if !thread.Send(t.Context(), launch, "retry an interrupted provider call") {
		t.Fatal("start retry fixture")
	}
	until(t, &thread, func() bool { return strings.Contains(thread.Usage().Notice, "retry scheduled") })
	if got := thread.Usage(); got.Total != 8 || !got.Reported || got.Partial || got.ContextKnown || strings.Contains(got.Notice, "secret") {
		t.Fatalf("retry in progress = %+v", got)
	}
	close(releaseRetry)
	settle(t, &thread)
	if got := thread.Usage(); got.Total != 8 || got.Notice != "" || got.Partial || !got.ContextKnown {
		t.Fatalf("retry settlement = %+v", got)
	}
	if got := resumeAccounting(t, launch, thread.SavedID()).Usage(); got.Total != 8 || got.Partial || got.Notice != "" || got.ContextKnown {
		t.Fatalf("reopened retry usage = %+v", got)
	}
	if !thread.Send(t.Context(), launch, "observe permanent quota") {
		t.Fatal("start quota fixture")
	}
	settle(t, &thread)
	if got := thread.Usage(); got.Notice != "Provider quota exhausted" || !got.Partial || got.ContextKnown || got.Total != 8 {
		t.Fatalf("quota settlement = %+v", got)
	}
}

func TestResumeUsageRollupCoverage(t *testing.T) {
	cases := []struct {
		name, usage string
		want        session.Usage
	}{
		{"missing", "", session.Usage{HistoryMissing: true, Partial: true}},
		{"null", "null", session.Usage{HistoryMissing: true, Partial: true}},
		{"invalid", `{"in":-5}`, session.Usage{HistoryMissing: true, Partial: true}},
		{"legacy total includes children", `{"in":84,"out":16,"cached":5,"in_parent":60,"out_parent":10}`, session.Usage{Total: 100, Input: 84, Output: 16, Cached: 5, Reported: true, Partial: true}},
		{"known partial", `{"in":30,"out":2,"cached":2,"cache_targets":[{"settled_tasks":2,"missing_usage_tasks":1}]}`, session.Usage{Total: 32, Input: 30, Output: 2, Cached: 2, Reported: true, Partial: true}},
		{"reported zero", `{"cache_targets":[{"settled_tasks":1,"reported_zero_usage_tasks":1}]}`, session.Usage{Reported: true}},
		{"all unreported", `{"cache_targets":[{"settled_tasks":1,"missing_usage_tasks":1}]}`, session.Usage{Partial: true}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			launch := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
				calls.Add(1)
				return func(yield func(llm.CompletionChunk, error) bool) {
					yield(llm.CompletionChunk{Content: "new reply", UsageReported: true, Usage: llm.Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7}}, nil)
				}
			})
			store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "usage.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			launch.Store = store
			history, err := json.Marshal([]llm.Message{{Role: llm.RoleUser, Content: "saved question"}, {Role: llm.RoleAssistant, Content: "saved answer"}})
			if err != nil {
				t.Fatal(err)
			}
			record := db.SessionRecord{ID: "usage-fixture", Workspace: launch.Root, Label: "usage", ContextJSON: history, LastUsageJSON: []byte(test.usage), MessageCount: 2, CreatedAt: time.Now()}
			reducer := transcript.NewReducer()
			for _, event := range []any{
				transcript.UserSubmitted{Text: "saved question"},
				transcript.TurnStarted{TurnID: "saved-turn"},
				transcript.AssistantDelta{TurnID: "saved-turn", Delta: "saved answer"},
				transcript.TurnFinished{TurnID: "saved-turn"},
			} {
				if _, err := reducer.Apply(event); err != nil {
					t.Fatalf("saved transcript event %T: %v", event, err)
				}
			}
			update, err := engine.TranscriptUpdate(record, 0, reducer.Thread())
			if err != nil {
				t.Fatal(err)
			}
			if err := store.CommitCompletedTurn(t.Context(), record, update); err != nil {
				t.Fatal(err)
			}
			thread, _, err := session.Resume(t.Context(), launch, record.ID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(thread.Close)
			want := test.want
			want.Window = 128000
			if got := thread.Usage(); got != want || calls.Load() != 0 {
				t.Fatalf("resume = %+v (calls %d); want %+v", got, calls.Load(), want)
			}
			sendRenameFixtureTurn(t, &thread, launch, "add one observed turn")
			got := thread.Usage()
			if got.Total != want.Total+7 || got.Input != want.Input+5 || got.Output != want.Output+2 || !got.Reported || got.Partial != want.Partial || got.HistoryMissing != want.HistoryMissing || !got.ContextKnown {
				t.Fatalf("continued usage = %+v, previous = %+v", got, want)
			}
			reopened := resumeAccounting(t, launch, thread.SavedID()).Usage()
			got.ContextUsed, got.ContextKnown, got.Estimated = 0, false, false
			if got != reopened {
				t.Fatalf("continued rollup changed on reopen: %+v vs %+v", got, reopened)
			}
		})
	}
}

func TestUsageRetainsCompactionNoticeAfterSettlement(t *testing.T) {
	var calls int
	launch := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		calls++
		return func(yield func(llm.CompletionChunk, error) bool) {
			chunk := llm.CompletionChunk{UsageReported: true, Usage: llm.Usage{PromptTokens: 12_000, TotalTokens: 12_000}}
			if calls <= 8 {
				chunk.Content = strings.Repeat("working notes ", 1024)
				chunk.ToolCalls = []llm.ToolCall{{ID: strconv.Itoa(calls), Type: "function", Function: llm.ToolCallFunction{Name: "read", Arguments: `{"path":"fixture-` + strconv.Itoa(calls) + `"}`}}}
			} else {
				chunk.Content = "done"
			}
			yield(chunk, nil)
		}
	})
	prepare := launch.Prepare
	launch.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		s, target, err := prepare(ctx, root)
		if err != nil {
			return s, target, err
		}
		target.Window = 12_000
		if err := s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyProgrammaticTools, "off"); err != nil {
			return s, target, err
		}
		return s, target, s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyCompactEngine, "structural")
	}
	var thread session.Thread
	t.Cleanup(thread.Close)
	sendRenameFixtureTurn(t, &thread, launch, "gather enough evidence to compact")
	got := thread.Usage()
	if got.Total != 9*12_000 || got.Partial || !got.ContextKnown || got.Window != 12_000 || !strings.Contains(got.Notice, "Context compacted") {
		t.Fatalf("compaction settlement = %+v (attempts %d)", got, calls)
	}
}
