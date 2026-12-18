package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
)

func reopenContinuationStore(t *testing.T, path string) *db.Store {
	t.Helper()
	store, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestSettledSessionContinuesWithoutTea(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "storage retry"}[retry], func(t *testing.T) {
			testPlainHandoff(t, retry)
		})
	}
}

func testPlainHandoff(t *testing.T, retry bool) {
	t.Helper()
	ctx := t.Context()
	f := newBeforeFixture(t)
	f.provider.check = func(context.Context) {}
	f.live.SetLimits(5120, 0, 0, 0)
	f.live.SetContextWindow(128000)
	settleRewindTurn(t, f, "completed input")
	f.ui.Update(tea.PasteMsg{Content: "unsent draft"})
	if err := f.ui.FlushSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	id, root := f.ui.SessionIdentity(), f.ws.Root()
	state, err := f.store.GetSessionResumeState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.PrepareSavedSession(state, id, root)
	if err != nil {
		t.Fatal(err)
	}
	before := prepared.Snapshot()
	if before.ExactHead == nil || before.ExactHead.SettledTurnID == "" || before.DraftText != "unsent draft" || !reflect.DeepEqual(before.Transcript.Entries(), f.ui.CanonicalThread().Entries()) {
		t.Fatal("source did not settle with draft and canonical transcript")
	}
	if err := f.live.Close(ctx); err != nil {
		t.Fatal(err)
	}
	f.sink.Close()
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}

	store := reopenContinuationStore(t, f.storePath)
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	var requests [][]llm.Message
	provider := &beforeProvider{request: func(req llm.CompletionRequest) {
		requests = append(requests, llm.CloneMessages(req.Messages))
	}}
	provider.check = func(ctx context.Context) {
		checkpoints, err := store.ListSessionCheckpoints(ctx, id)
		if err != nil || len(checkpoints) != 2 {
			t.Errorf("BEFORE not committed at dispatch: count=%d err=%v", len(checkpoints), err)
		}
		if retry {
			_, err := store.DB().ExecContext(ctx, `CREATE TRIGGER reject_continuation BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT, 'injected save failure'); END`)
			if err != nil {
				t.Error(err)
			}
		}
	}
	target := engine.TargetUpdate{Provider: provider, Spec: engine.ProviderSpec{Name: "openai", Model: "wrong-model"}}
	if _, err := engine.OpenContinuation(ctx, store, id, ws, target); !errors.Is(err, rewind.ErrTarget) {
		t.Fatalf("mismatched activation: %v", err)
	}
	target.Spec.Model = "saved-model"
	wrong := target
	wrong.Provider = wrongRoute{provider}
	if _, err := engine.OpenContinuation(ctx, store, id, ws, wrong); !errors.Is(err, rewind.ErrTarget) {
		t.Fatalf("provider implementation mismatch: %v", err)
	}
	plain, err := engine.OpenContinuation(ctx, store, id, ws, target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plain.Close(context.WithoutCancel(ctx)) })
	got := plain.Restored()
	if len(requests) != 0 || got.ID != id || got.Workspace != root || !reflect.DeepEqual(got.ExactHead, before.ExactHead) ||
		!reflect.DeepEqual(got.Context, before.Context) || !reflect.DeepEqual(got.Plan, before.Plan) || !reflect.DeepEqual(got.MCPActivations, before.MCPActivations) ||
		got.DraftText != before.DraftText || !reflect.DeepEqual(got.DraftAttachments, before.DraftAttachments) ||
		got.Transcript.Revision() != before.Transcript.Revision() || !reflect.DeepEqual(got.Transcript.Entries(), before.Transcript.Entries()) {
		t.Fatal("restore changed state or ran the provider")
	}
	err = plain.Continue(ctx, "next input")
	if retry {
		if err == nil || !strings.Contains(err.Error(), "injected save failure") {
			t.Fatalf("expected failed full save, got %v", err)
		}
		checkClaimedContinuation(t, store, id, ws, target)
		if _, err := store.DB().ExecContext(ctx, "DROP TRIGGER reject_continuation"); err != nil {
			t.Fatal(err)
		}
		err = plain.RetrySave(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.Continue(ctx, "next input"); !errors.Is(err, engine.ErrRuntimeBusy) {
		t.Fatalf("continuation consumed twice: %v", err)
	}
	if err := plain.RetrySave(ctx); !errors.Is(err, engine.ErrRuntimeBusy) {
		t.Fatalf("duplicate save accepted: %v", err)
	}
	if len(requests) != 1 {
		t.Fatalf("got %d provider calls, want exactly one", len(requests))
	}
	var conversation []string
	for _, msg := range requests[0] {
		if msg.Role == "user" || msg.Role == "assistant" {
			conversation = append(conversation, msg.Role+":"+msg.Content)
		}
	}
	if !reflect.DeepEqual(conversation, []string{"user:completed input", "assistant:answer", "user:next input"}) {
		t.Fatalf("provider conversation: %q", conversation)
	}
	if err := plain.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	checkReopenedContinuation(t, f.storePath, before, state, target)
	if len(requests) != 1 {
		t.Fatal("reverse handoff ran the provider")
	}
}

func checkReopenedContinuation(t *testing.T, path string, before engine.SavedSessionSnapshot, state db.SessionResumeState, target engine.TargetUpdate) {
	t.Helper()
	ctx := t.Context()
	id, root := before.ID, before.Workspace
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	last := reopenContinuationStore(t, path)
	final, err := last.GetSessionResumeState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := engine.PrepareSavedSession(final, id, root)
	if err != nil {
		t.Fatal(err)
	}
	after := updated.Snapshot()
	if after.RecoveryNeeded || after.ExactHead == nil || after.ExactHead.SettledTurnID == before.ExactHead.SettledTurnID ||
		after.ExactHead.Target != before.ExactHead.Target || after.ExactHead.EventWatermark != after.Transcript.Revision() ||
		after.DraftText != before.DraftText || !reflect.DeepEqual(after.Plan, before.Plan) || !reflect.DeepEqual(after.MCPActivations, before.MCPActivations) ||
		!reflect.DeepEqual(final.Session.DiffBodiesJSON, state.Session.DiffBodiesJSON) {
		t.Fatal("reopen lost the paired exact head or saved details")
	}
	old, current := before.Transcript.Entries(), after.Transcript.Entries()
	if len(current) < len(old)+2 || !reflect.DeepEqual(current[:len(old)], old) || current[len(old)].Payload.Text != "next input" {
		t.Fatal("reopen changed prior occurrences or lost the new prompt")
	}
	if len(after.Context) != len(before.Context)+2 || !reflect.DeepEqual(after.Context[:len(before.Context)], before.Context) || after.Context[len(before.Context)].Content != "next input" || after.Context[len(after.Context)-1].Content != "answer" {
		t.Fatal("reopen changed provider history")
	}
	var usage engine.SessionUsageSnapshot
	if err := json.Unmarshal(final.Session.LastUsageJSON, &usage); err != nil || usage.Turns != 2 {
		t.Fatalf("usage after reopen: turns=%d err=%v", usage.Turns, err)
	}
	var roots int
	for _, bucket := range usage.CacheTargets {
		if bucket.Provider == target.Spec.Name && bucket.Model == target.Spec.Model {
			roots += bucket.RootTasks
		}
	}
	if roots == 0 {
		t.Fatalf("missing continuation target usage: %+v", usage.CacheTargets)
	}
	checkpoints, err := last.ListSessionCheckpoints(ctx, id)
	if err != nil || len(checkpoints) != 2 {
		t.Fatalf("checkpoint count=%d err=%v", len(checkpoints), err)
	}
	found := false
	for _, item := range checkpoints {
		record, err := last.GetSessionCheckpoint(ctx, id, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		checkpoint, err := rewind.Load(ctx, last, record)
		if err != nil {
			t.Fatal(err)
		}
		boundary, err := checkpoint.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if boundary.Boundary.PromptID == current[len(old)].ID {
			found = boundary.Boundary.PromptText == "next input" && boundary.Boundary.SettledTurnID == before.ExactHead.SettledTurnID && reflect.DeepEqual(boundary.Context, before.Context)
		}
	}
	if !found {
		t.Fatal("missing bound BEFORE checkpoint for continuation")
	}
	live := engine.NewLiveRunner(target.Provider, ws, target.Spec.Model)
	defer live.Close(ctx)
	live.ApplyTarget(target)
	ui := tui.New()
	settings := engine.NewSettings(last, nil, nil, root)
	settings.Registry = nil
	ui.SetSettings(settings)
	ui.SetLiveRunner(live)
	if err := ui.ResumeSavedSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	if ui.ComposerText() != "unsent draft" || !reflect.DeepEqual(ui.CanonicalThread().Entries(), current) || !reflect.DeepEqual(live.ContextSnapshot(), after.Context) {
		t.Fatal("reverse handoff did not preserve the settled session")
	}
}

type wrongRoute struct{ *beforeProvider }

func (wrongRoute) Name() string { return "different-provider" }

func checkClaimedContinuation(t *testing.T, store *db.Store, id string, ws code.Workspace, target engine.TargetUpdate) {
	t.Helper()
	ctx := t.Context()
	if other, err := engine.OpenContinuation(ctx, store, id, ws, target); !errors.Is(err, engine.ErrRuntimeBusy) {
		if other != nil {
			_ = other.Close(ctx)
		}
		t.Fatalf("accepted an unsettled BEFORE: %v", err)
	}
	state, err := store.GetSessionResumeState(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := engine.PrepareSavedSession(state, id, ws.Root())
	if err != nil || prepared.Snapshot().DraftText != "unsent draft" {
		t.Fatalf("composer draft lost before settlement: %v", err)
	}
}

func TestContinuationExclusiveUntilSettled(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "provider failure", true: "cancel on close"}[cancel], func(t *testing.T) {
			testContinuationExclusive(t, cancel)
		})
	}
}

func testContinuationExclusive(t *testing.T, cancel bool) {
	t.Helper()
	ctx := t.Context()
	f := newBeforeFixture(t)
	f.provider.check = func(context.Context) {}
	settleRewindTurn(t, f, "first")
	f.ui.Update(tea.PasteMsg{Content: "unsent draft"})
	if err := f.ui.FlushSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	id := f.ui.SessionIdentity()
	if err := f.live.Close(ctx); err != nil {
		t.Fatal(err)
	}
	f.sink.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	provider := &beforeProvider{check: func(context.Context) {
		close(entered)
		<-release
	}, err: errors.New("stream interrupted")}
	if cancel {
		provider.err = context.Canceled
	}
	target := engine.TargetUpdate{Provider: provider, Spec: engine.ProviderSpec{Name: "openai", Model: "saved-model"}}
	open := func() *engine.Continuation {
		t.Helper()
		c, err := engine.OpenContinuation(ctx, f.store, id, f.ws, target)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(context.WithoutCancel(ctx)) })
		return c
	}
	first, stale := open(), open()
	result := make(chan error, 1)
	go func() { result <- first.Continue(ctx, "second") }()
	select {
	case err := <-result:
		t.Fatalf("did not dispatch: %v", err)
	case <-entered:
	}
	defer func() {
		if release != nil {
			close(release)
			<-result
		}
	}()
	checkClaimedContinuation(t, f.store, id, f.ws, target)
	if err := stale.Continue(ctx, "stale"); !errors.Is(err, db.ErrCheckpointConflict) {
		t.Fatalf("stale initial source: %v", err)
	}
	if cancel {
		deadline, stop := context.WithCancel(ctx)
		stop()
		if err := first.Close(deadline); !errors.Is(err, context.Canceled) {
			t.Fatalf("close did not respect caller deadline: %v", err)
		}
	}
	close(release)
	err := <-result
	release = nil
	failure, ok := errors.AsType[*engine.TurnError](err)
	if !ok || (!cancel && failure.Reason != runner.TerminalError) || (cancel && !errors.Is(err, context.Canceled)) {
		t.Fatalf("lost execution failure: %v", err)
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if got := open().Restored(); got.DraftText != "unsent draft" || got.ExactHead.PendingCheckpointID != "" {
		t.Fatal("terminal outcome did not settle the claimed head with original draft")
	}
}
