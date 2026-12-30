package session_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

const usagePrompt = "private-prompt-usage-canary"

func accountingLaunch(t *testing.T, chunks ...llm.CompletionChunk) session.Launch {
	t.Helper()
	var calls atomic.Int32
	return setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			i := int(calls.Add(1)) - 1
			if i >= len(chunks) {
				t.Errorf("unexpected provider call %d", i+1)
				return
			}
			chunk := chunks[i]
			chunk.Content = "private-reply-usage-canary"
			yield(chunk, nil)
		}
	})
}

func openUsageStore(t *testing.T, path string) *db.Store {
	t.Helper()
	store, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func resumeAccounting(t *testing.T, launch session.Launch, id string) *session.Thread {
	t.Helper()
	thread, _, err := session.Resume(t.Context(), launch, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(thread.Close)
	return &thread
}

func reportedExecution(amount float64, currency llm.Currency) *llm.ExecutionObservation {
	return &llm.ExecutionObservation{
		GatewayCallID: "private-provider-call-usage-canary",
		ReportedCost:  llm.ReportedCost{Amount: amount, Currency: currency, Reported: true, CoverageKnown: true, Source: "private-cost-source-usage-canary"},
	}
}

func decodeSavedUsage(t *testing.T, record db.SessionRecord) engine.SessionUsageSnapshot {
	t.Helper()
	var usage engine.SessionUsageSnapshot
	if err := json.Unmarshal(record.LastUsageJSON, &usage); err != nil {
		t.Fatalf("decode saved usage: %v", err)
	}
	if strings.Contains(string(record.LastUsageJSON), "-usage-canary") {
		t.Error("saved usage contains conversation text or raw provider metadata")
	}
	if usage.CostUSD != 0 || usage.CostParentUSD != 0 {
		t.Error("provider-reported cost was stored as a pricing estimate")
	}
	return usage
}

func checkAccounting(t *testing.T, thread *session.Thread, want llm.Usage, wantCost session.Cost) {
	t.Helper()
	if got := thread.Usage(); got.Input != want.PromptTokens || got.Output != want.CompletionTokens || got.Total != want.TotalTokens || got.Cached != want.CachedTokens || !got.Reported || got.Partial || got.HistoryMissing {
		t.Errorf("thread usage = %+v; want complete reported %+v", got, want)
	}
	if got := thread.Cost(); got != wantCost {
		t.Errorf("thread cost = %+v; want %+v", got, wantCost)
	}
}

func TestUsagePersistsAcrossDesktopContinuation(t *testing.T) {
	first := llm.Usage{PromptTokens: 8, CompletionTokens: 3, TotalTokens: 18, CachedTokens: 2}
	second := llm.Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 10, CachedTokens: 1}
	launch := accountingLaunch(t,
		llm.CompletionChunk{UsageReported: true, Usage: first, Execution: reportedExecution(1.25, "EUR")},
		llm.CompletionChunk{UsageReported: true, Usage: second, Execution: reportedExecution(0.5, "EUR")},
		llm.CompletionChunk{UsageReported: true, Usage: second, Execution: reportedExecution(9, "")},
	)
	path := filepath.Join(t.TempDir(), "usage.db")
	launch.Store = openUsageStore(t, path)
	var original session.Thread
	t.Cleanup(original.Close)
	sendRenameFixtureTurn(t, &original, launch, usagePrompt)
	id := original.SavedID()
	if got := decodeSavedUsage(t, renameFixtureState(t, launch, id).Session); got.Turns != 1 || got.In != 8 || got.Out != 3 || got.Cached != 2 {
		t.Fatalf("first saved usage = %+v", got)
	}
	sendRenameFixtureTurn(t, &original, launch, "second turn")
	before := renameFixtureState(t, launch, id)
	if got := decodeSavedUsage(t, before.Session); got.Turns != 2 || got.In != 13 || got.Out != 5 || got.Cached != 3 {
		t.Fatalf("second saved usage = %+v", got)
	}
	original.Close()
	if err := launch.Store.Close(); err != nil {
		t.Fatal(err)
	}
	launch.Store = openUsageStore(t, path)
	resumed := resumeAccounting(t, launch, id)
	checkAccounting(t, resumed, llm.Usage{PromptTokens: 13, CompletionTokens: 5, TotalTokens: 28, CachedTokens: 3}, session.Cost{Amount: 1.75, Currency: "EUR", Reported: true})

	sendRenameFixtureTurn(t, resumed, launch, "continue in a new record")
	continuation := resumed.SavedID()
	if continuation == id {
		t.Fatal("continuation reused its source ID")
	}
	if got := decodeSavedUsage(t, renameFixtureState(t, launch, continuation).Session); got.Turns != 3 || got.In != 18 || got.Out != 7 || got.Cached != 4 {
		t.Errorf("saved continuation usage = %+v", got)
	}
	resumed.Close()
	checkAccounting(t, resumeAccounting(t, launch, continuation), llm.Usage{PromptTokens: 18, CompletionTokens: 7, TotalTokens: 38, CachedTokens: 4}, session.Cost{Amount: 1.75, Currency: "EUR", Reported: true, Partial: true})
	after := renameFixtureState(t, launch, id)
	assertSameConversation(t, before, after)
	if after.ContentVersion != before.ContentVersion || !bytes.Equal(after.Session.LastUsageJSON, before.Session.LastUsageJSON) {
		t.Fatal("continuation changed source accounting")
	}
}

func TestSavedUsageDistinguishesMissingFromReportedZero(t *testing.T) {
	for _, tc := range []struct {
		name     string
		reported bool
	}{
		{name: "missing"},
		{name: "reported zero", reported: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunk := llm.CompletionChunk{UsageReported: tc.reported}
			if tc.reported {
				chunk.Execution = reportedExecution(0, "EUR")
			}
			launch := accountingLaunch(t, chunk)
			launch.Store = openUsageStore(t, filepath.Join(t.TempDir(), "usage.db"))
			var thread session.Thread
			t.Cleanup(thread.Close)
			sendRenameFixtureTurn(t, &thread, launch, usagePrompt)
			id := thread.SavedID()
			got := decodeSavedUsage(t, renameFixtureState(t, launch, id).Session)
			var missing, zero int
			for _, target := range got.CacheTargets {
				missing += target.MissingUsageTasks
				zero += target.ReportedZeroUsageTasks
			}
			if missing+zero != 1 || (zero == 1) != tc.reported || got.In != 0 || got.Out != 0 || got.Cached != 0 {
				t.Errorf("saved token counts are not zero: %+v", got)
			}
			thread.Close()
			reopened := resumeAccounting(t, launch, id)
			if got := reopened.Usage(); got.Total != 0 || got.Reported != tc.reported || got.Partial == tc.reported || got.HistoryMissing {
				t.Errorf("reopened usage = %+v; want zero with Reported=%t, Partial=%t", got, tc.reported, !tc.reported)
			}
			if got := reopened.Cost(); got.Amount != 0 || got.Reported != tc.reported || got.Mixed || (tc.reported && (got.Currency != "EUR" || got.Partial)) {
				t.Errorf("reopened cost = %+v; want reported zero = %t", got, tc.reported)
			}
		})
	}
}

func TestProviderCostPersistsWithMixedCurrencies(t *testing.T) {
	launch := accountingLaunch(t,
		llm.CompletionChunk{UsageReported: true, Execution: reportedExecution(1, "EUR")},
		llm.CompletionChunk{UsageReported: true, Execution: reportedExecution(2, "JPY")},
	)
	launch.Store = openUsageStore(t, filepath.Join(t.TempDir(), "usage.db"))
	var thread session.Thread
	t.Cleanup(thread.Close)
	sendRenameFixtureTurn(t, &thread, launch, usagePrompt)
	sendRenameFixtureTurn(t, &thread, launch, "second currency")
	id, live := thread.SavedID(), thread.Cost()
	thread.Close()
	reopened := resumeAccounting(t, launch, id)
	if parts := reopened.Costs(); len(parts) != 2 || parts[0].Currency != "EUR" || parts[0].Amount != 1 || parts[1].Currency != "JPY" || parts[1].Amount != 2 {
		t.Fatalf("lost currency subtotals: %+v", parts)
	}
	if got := reopened.Cost(); got != live || !got.Mixed || got.Amount != 0 {
		t.Errorf("reopened mixed cost = %+v, live = %+v; want mixed without summing EUR and JPY", got, live)
	}
}

func TestUsageSaveConflictLeavesCommittedAccountingUnchanged(t *testing.T) {
	launch := accountingLaunch(t,
		llm.CompletionChunk{UsageReported: true, Usage: llm.Usage{PromptTokens: 5, TotalTokens: 5}, Execution: reportedExecution(1, "EUR")},
		llm.CompletionChunk{UsageReported: true, Usage: llm.Usage{PromptTokens: 7, TotalTokens: 7}, Execution: reportedExecution(2, "EUR")},
	)
	launch.Store = openUsageStore(t, filepath.Join(t.TempDir(), "usage.db"))
	var thread session.Thread
	t.Cleanup(thread.Close)
	sendRenameFixtureTurn(t, &thread, launch, usagePrompt)
	id := thread.SavedID()
	if err := launch.Store.RenameSession(t.Context(), id, "external edit"); err != nil {
		t.Fatal(err)
	}
	before := renameFixtureState(t, launch, id)
	sendRenameFixtureTurn(t, &thread, launch, "stale turn")
	after := renameFixtureState(t, launch, id)
	assertSameConversation(t, before, after)
	if after.ContentVersion != before.ContentVersion || !bytes.Equal(after.Session.LastUsageJSON, before.Session.LastUsageJSON) {
		t.Fatal("stale save changed committed accounting")
	}
	thread.Close()
	checkAccounting(t, resumeAccounting(t, launch, id), llm.Usage{PromptTokens: 5, TotalTokens: 5}, session.Cost{Amount: 1, Currency: "EUR", Reported: true})
}
