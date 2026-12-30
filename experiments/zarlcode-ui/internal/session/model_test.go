package session_test

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
)

func TestModelSwitchIsLocalAndKeepsHistory(t *testing.T) {
	name := backends.DefaultBuiltinName.String()
	choice := prefs.ModelSelection{Provider: name, Model: "test-local-alias"}
	launch := modelFixture(t, func(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			yield(llm.CompletionChunk{Content: "existing answer", UsageReported: true, Usage: llm.Usage{PromptTokens: 10, TotalTokens: 10}}, nil)
		}
	}, choice)
	var first, other session.Thread
	t.Cleanup(first.Close)
	t.Cleanup(other.Close)
	if _, err := first.BeginModelSwitch(t.Context(), choice); !errors.Is(err, session.ErrModelNotReady) {
		t.Fatalf("empty thread switch = %v", err)
	}
	for _, th := range []*session.Thread{&first, &other} {
		if !th.Send(t.Context(), launch, "existing question") {
			t.Fatal("start fixture turn")
		}
		if _, err := th.BeginModelSwitch(t.Context(), choice); !errors.Is(err, engine.ErrRuntimeBusy) {
			t.Fatalf("active thread switch = %v", err)
		}
		settle(t, th)
	}
	before := first.ModelLabel("unused")
	beforeUsage := first.Usage()
	if !beforeUsage.ContextKnown || beforeUsage.Window != 128000 || beforeUsage.Total != 10 {
		t.Fatalf("initial target usage = %+v", beforeUsage)
	}
	current, choices, err := first.ModelChoices(t.Context())
	if err != nil || current != (prefs.ModelSelection{Provider: name, Model: "initial-model"}) || !slices.Contains(choices, choice) {
		t.Fatalf("model choices = %v, %v, %v", current, choices, err)
	}
	switchModel := func(selection prefs.ModelSelection, cancel bool) error {
		t.Helper()
		op, err := first.BeginModelSwitch(t.Context(), selection)
		if err != nil {
			t.Fatalf("begin switch: %v", err)
		}
		defer op.Close()
		if got := first.ModelLabel("unused"); got != before {
			t.Fatalf("preparation changed target: %q", got)
		}
		if cancel {
			op.Cancel()
		}
		return finishModelSwitch(t, &first, op)
	}
	if err := switchModel(choice, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled switch = %v", err)
	}
	if err := switchModel(prefs.ModelSelection{Provider: "unregistered-test-provider", Model: "model"}, false); !errors.Is(err, backends.ErrProviderNotFound) {
		t.Fatalf("unregistered model switch = %v", err)
	}
	if got := first.Usage(); got != beforeUsage {
		t.Fatalf("rejected switches changed usage: before %+v, after %+v", beforeUsage, got)
	}
	localChoice := prefs.ModelSelection{Provider: name, Model: "only-this-conversation"}
	if err := switchModel(localChoice, false); err != nil {
		t.Fatalf("apply switch: %v", err)
	}
	if got := first.ModelLabel("unused"); got != name+" / "+localChoice.Model {
		t.Fatalf("new live model = %q", got)
	}
	if got := other.ModelLabel("unused"); got != before {
		t.Fatalf("other conversation changed model to %q", got)
	}
	if first.Len() != 2 {
		t.Fatalf("switch changed history length to %d", first.Len())
	}
	if _, last := first.Message(1); last != "existing answer" {
		t.Fatalf("switch changed history: %q", last)
	}
	// The configured candidate came from this workspace. Neither it nor the
	// absent global preference should have been written by preparation/apply.
	s, _, err := launch.Prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	wantWindow := s.Registry.ResolveContextWindowCached(localChoice.Provider, localChoice.Model)
	if wantWindow <= 0 {
		wantWindow = engine.LiveContextWindow
	}
	if got := first.Usage(); got.Window != wantWindow || got.ContextKnown || got.Estimated || got.ContextUsed != 0 || got.Total != beforeUsage.Total || !got.Reported {
		t.Fatalf("usage after switching target = %+v (window %d)", got, wantWindow)
	}
	if got := other.Usage(); got != beforeUsage {
		t.Fatalf("switch changed usage in another conversation: %+v", got)
	}
	if got, err := s.Svc.GetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyModel); err != nil || got.Value != choice.Model {
		t.Fatalf("workspace preference = %q, %v", got.Value, err)
	}
	if _, err := s.Svc.GetSetting(t.Context(), prefs.ScopeGlobal, prefs.KeyModel); !errors.Is(err, prefs.ErrNotFound) {
		t.Fatalf("global model preference = %v", err)
	}
}

func TestModelSwitchRechecksTurnAdmission(t *testing.T) {
	var th session.Thread
	name := backends.DefaultBuiltinName.String()
	choice := prefs.ModelSelection{Provider: name, Model: "test-local-alias"}
	started := make(chan struct{})
	launch := modelFixture(t, func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			if req.Messages[len(req.Messages)-1].Content == "hold turn" {
				close(started)
				<-ctx.Done()
				return
			}
			yield(llm.CompletionChunk{Content: "existing answer"}, nil)
		}
	}, choice)
	t.Cleanup(th.Close)
	if !th.Send(t.Context(), launch, "existing question") {
		t.Fatal("start initial turn")
	}
	settle(t, &th)
	op, err := th.BeginModelSwitch(t.Context(), choice)
	if err != nil {
		t.Fatal(err)
	}
	defer op.Close()
	if !th.Send(t.Context(), launch, "hold turn") {
		t.Fatal("start holding turn")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("holding turn never started")
	}
	if err := finishModelSwitch(t, &th, op); !errors.Is(err, engine.ErrRuntimeBusy) {
		t.Fatalf("switch during run = %v", err)
	}
	if got := th.ModelLabel("unused"); got != name+" / initial-model" {
		t.Fatalf("rejected model switch changed target: %q", got)
	}
	th.Stop()
	settle(t, &th)
}

func modelFixture(t *testing.T, client provider, choice prefs.ModelSelection) session.Launch {
	t.Helper()
	launch := setup(t, client)
	prepare := launch.Prepare
	s, target, err := prepare(t.Context(), launch.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Svc.SetModelSelection(t.Context(), prefs.ScopeWorkspace, choice); err != nil {
		t.Fatal(err)
	}
	target.Spec.Name, target.Spec.Model = choice.Provider, "initial-model"
	launch.Prepare = func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error) {
		return s, target, nil
	}
	return launch
}

func finishModelSwitch(t *testing.T, thread *session.Thread, op *session.ModelSwitch) error {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if done, err := thread.FinishModelSwitch(op); done {
			return err
		}
		runtime.Gosched()
	}
	t.Fatal("model switch did not settle")
	return nil
}
