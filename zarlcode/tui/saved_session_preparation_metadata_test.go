package tui_test

import (
	"bytes"
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestPreparedSessionRecoveryPreservesOriginalMetadata(t *testing.T) {
	t.Parallel()
	for _, exact := range []bool{false, true} {
		name := "legacy"
		if exact {
			name = "exact opaque"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			control := recoveryControl("new-control", "original-turn", "build", 'b')
			thread := reduceRecoveryThread(t, transcript.UserSubmitted{Text: "request"})
			store, workspace, id := recoverySession(t, thread, []runner.ReplayControl{control})
			record, err := store.GetSession(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			record.Provider, record.Model = "openai", "model"
			record.PlanJSON = []byte(`{"steps":[],"future":"plan-canary"}`)
			record.DiffBodiesJSON = []byte(`{"future":"diff-canary"}`)
			record.LastUsageJSON = []byte(`{"future":"usage-canary"}`)
			messages := []llm.Message{{Role: llm.RoleUser, Parts: []llm.ContentPart{llm.TextPart("opaque\xff\x00")}}}
			if exact {
				record.ContextJSON, err = rewind.EncodeResume(thread.Revision(), messages,
					rewind.Target{Provider: "openai", Model: "model"}, "settled", 1, rewind.InitialContinuation{})
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := store.SaveSession(t.Context(), record); err != nil {
				t.Fatal(err)
			}
			before, err := store.GetSession(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			ws, err := code.NewWorkspace(workspace)
			if err != nil {
				t.Fatal(err)
			}
			provider := &beforeProvider{check: func(context.Context) { t.Error("preparation dispatched inference") }}
			live := engine.NewLiveRunner(provider, ws, "model")
			live.SetProviderSpec(provider, engine.ProviderSpec{Name: "openai", Model: "model"})
			testCtx := t.Context()
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(testCtx), 5*time.Second)
				defer cancel()
				if err := live.Close(ctx); err != nil {
					t.Error(err)
				}
			})
			settings := engine.NewSettings(store, nil, nil, workspace)
			settings.Registry = nil
			ui := tui.New()
			ui.SetLiveRunner(live)
			ui.SetSettings(settings)
			if err := ui.ResumeSavedSession(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			after, err := store.GetSession(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after.PlanJSON, before.PlanJSON) || !bytes.Equal(after.DiffBodiesJSON, before.DiffBodiesJSON) || !bytes.Equal(after.LastUsageJSON, before.LastUsageJSON) {
				t.Fatal("recovery rebuilt optional metadata from decoded presentation state")
			}
			stored, err := store.GetSessionTranscript(t.Context(), id)
			if err != nil || stored.Revision != thread.Revision()+1 {
				t.Fatalf("request-control recovery not committed: %v", err)
			}
			if exact {
				head, err := rewind.DecodeResume(after.ContextJSON)
				if err != nil || head.Revision != stored.Revision || head.SettledTurnID != "settled" || head.EventWatermark != 1 || !reflect.DeepEqual(head.Context, messages) {
					t.Fatalf("recovery changed exact metadata or opaque bytes: %v", err)
				}
			} else if !bytes.Equal(after.ContextJSON, before.ContextJSON) {
				t.Fatal("legacy recovery rewrote conversation context")
			}
		})
	}
}
