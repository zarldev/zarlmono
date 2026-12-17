package engine

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/zarldev/zarlmono/zarlcode/rewind"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	agentcompact "github.com/zarldev/zarlmono/zkit/agent/compact"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// ContextCache threads multi-turn context across runs. Each turn runs
// with the accumulated context as TaskSpec.Context; the run's result
// Messages (the runner strips the re-built-each-turn system prompt)
// become the next turn's context, so the agent sees its own prior tool
// calls and answers.
//
// Run serializes turns under a gate: a second submit blocks until the
// first turn finishes, then runs with that turn's context — sequential,
// continuous chat without concurrent runs corrupting the context.
type ContextCache struct {
	mu      contextGate
	context []llm.Message
	// exact retains strict checkpoint semantics through later dispatches. Legacy
	// Restore deliberately resets it and continues to repair old session data.
	exact bool
}

// run executes one turn via exec (the runner.Run call), threading the
// accumulated context in as Context and recording the result's messages
// for the next turn. Even on a terminal error the runner returns the
// context accumulated up to the failure, and every assistant tool_use is
// always paired with its tool result before any error path returns (the
// dispatch loop appends a result for each call unconditionally), so the
// partial context is coherent to thread back. Recording it preserves the
// turn's productive tool work instead of discarding it on a provider
// flake. Empty messages (e.g. an early setup error) leave context as-is.
//
// Run encodes terminal failures in the TaskResult (Reason=error) and
// publishes them as an OnConversationEnded(Reason=error) event, which the
// TUI surfaces as an error toast + log + idle-clear (see
// Session.applyConversationEnded). Only admission and setup errors escape
// transition: no runner event exists to settle an undispatched turn.
func (c *ContextCache) transition(ctx context.Context, spec runner.TaskSpec, setup func(runner.TaskSpec) (func() runner.TaskResult, error), finish func()) error {
	if err := c.mu.acquire(ctx); err != nil {
		return err
	}
	defer c.mu.Unlock()
	// Finalize the lifecycle after committing context, before admitting the
	// next serialized turn. Also runs on setup failure and panic unwind.
	defer finish()

	if spec.ID == "" {
		spec.ID = taskscope.ID(uuid.NewString())
	}
	repaired := c.context
	if !c.exact {
		repaired, _ = agentcompact.RepairToolPairing(c.context)
	}
	spec.Context = cloneMessages(repaired)
	exec, err := setup(spec)
	if err != nil {
		return err
	}
	c.context = cloneMessages(repaired)
	res := exec()
	if len(res.Messages) > 0 {
		c.context = cloneMessages(res.Messages)
	}
	return nil
}

func (c *ContextCache) run(prompt string, exec func(runner.TaskSpec) runner.TaskResult) {
	c.runSpec(runner.TaskSpec{Prompt: prompt}, exec)
}

func (c *ContextCache) runSpec(spec runner.TaskSpec, exec func(runner.TaskSpec) runner.TaskResult) {
	_ = c.transition(context.Background(), spec, func(seed runner.TaskSpec) (func() runner.TaskResult, error) {
		return func() runner.TaskResult { return exec(seed) }, nil
	}, func() {})
}

func (c *ContextCache) snapshot() []llm.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneMessages(c.context)
}

func cloneMessages(messages []llm.Message) []llm.Message {
	return llm.CloneMessages(messages)
}

// restore replaces the context cache with a persisted context cache. A
// saved blob can be partially written (crash mid-save) or externally edited,
// leaving a tool_use without its tool_result (or vice-versa) — which strict
// providers reject with a 400 on every subsequent turn, permanently bricking
// -continue for that session. RepairToolPairing rebalances the pairing on the
// way in so a corrupt blob degrades to a warning + truncation instead.
func (c *ContextCache) restore(context []llm.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.restoreLocked(context)
}

// restoreLocked requires the context gate to be held by the caller.
func (c *ContextCache) restoreLocked(context []llm.Message) {
	repaired, changed := agentcompact.RepairToolPairing(cloneMessages(context))
	if changed > 0 {
		slog.Warn("restore: repaired unbalanced tool-call pairing in saved context",
			"stripped_or_dropped", changed, "before", len(context), "after", len(repaired))
	}
	c.context = repaired
	c.exact = false
}

func (c *ContextCache) compactNow(ctx context.Context, compactor agentcompact.Compactor, sink runner.EventSink) (ManualCompactionResult, error) {
	if err := c.mu.acquire(ctx); err != nil {
		return ManualCompactionResult{}, err
	}
	defer c.mu.Unlock()
	before := len(c.context)
	if before == 0 {
		return ManualCompactionResult{MessagesBefore: 0, MessagesAfter: 0, Engine: agentcompact.EngineTiered}, nil
	}
	repaired, changed := cloneMessages(c.context), 0
	if !c.exact {
		repaired, changed = agentcompact.RepairToolPairing(repaired)
	}
	if changed > 0 {
		slog.WarnContext(ctx, "manual compact: repaired unbalanced tool-call pairing before compaction",
			"stripped_or_dropped", changed, "before", len(c.context), "after", len(repaired))
	}
	keep := agentcompact.AdaptiveKeepRecent(repaired, coderunner.AdaptiveKeepTargetTokens, coderunner.AdaptiveKeepMin, coderunner.AdaptiveKeepMax)
	keep = agentcompact.KeepRecentExchange(repaired, keep)
	res, err := compactor.Compact(ctx, cloneMessages(repaired), keep)
	if sink != nil && res.Inference != nil {
		sink.OnCompactionSettled(ctx, runner.CompactionSettled{TaskID: "manual-compact", Inference: res.Inference.Clone(), Err: err})
	}
	if err != nil {
		return ManualCompactionResult{}, fmt.Errorf("compact now: %w", err)
	}
	c.context = repaired
	if len(res.History) > 0 {
		c.context = cloneMessages(res.History)
	}
	after := len(c.context)
	out := ManualCompactionResult{MessagesBefore: before, MessagesAfter: after, BytesTrimmed: res.BytesTrimmed, Engine: res.Engine}
	if sink != nil && (before != after || res.BytesTrimmed > 0) {
		sink.OnCompactionApplied(ctx, runner.CompactionApplied{
			TaskID:         "manual-compact",
			MessagesBefore: before,
			MessagesAfter:  after,
			BytesTrimmed:   res.BytesTrimmed,
			Engine:         res.Engine,
		})
	}
	return out, nil
}

// Run executes a turn and threads its returned messages into subsequent turns.
func (c *ContextCache) Run(prompt string, exec func(runner.TaskSpec) runner.TaskResult) {
	c.run(prompt, exec)
}

// Restore replaces context after repairing incomplete tool-call pairs.
func (c *ContextCache) Restore(context []llm.Message) { c.restore(context) }

// Compact applies compactor to the current context without changing context on failure.
func (c *ContextCache) Compact(ctx context.Context, compactor agentcompact.Compactor, sink runner.EventSink) (ManualCompactionResult, error) {
	return c.compactNow(ctx, compactor, sink)
}

// Snapshot returns a concurrency-safe copy of the context cache.
func (c *ContextCache) Snapshot() []llm.Message { return c.snapshot() }

// RestoreCheckpoint replaces the context with an already validated immutable
// checkpoint and disables legacy pairing repair on subsequent dispatches and
// manual compaction. Failure leaves the cache unchanged. This cache-level method
// does not establish LiveRunner admission or activate a session.
func (c *ContextCache) RestoreCheckpoint(checkpoint rewind.Checkpoint) error {
	snapshot, err := checkpoint.Snapshot()
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.context = snapshot.Context
	c.exact = true
	return nil
}
