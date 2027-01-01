package runner

import (
	"context"
	"errors"
	"fmt"

	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/options"
)

// ErrNoProgress ends automatic iteration, retaining paired history for an
// explicit new request. It is not a provider retry or an approval request.
var ErrNoProgress = errors.New("no_progress: repeated observations")

// BatchGuard shares observation state with the tool source. Only a single
// top-level request is eligible for preemption. A multi-call turn must settle
// intact, even if an early read looks redundant. FinishBatch runs after join.
type BatchGuard interface {
	CheckSingle(context.Context, tools.ToolCall) error
	FinishBatch(context.Context) BatchDecision
	ForgetTask(taskscope.ID)
}

// BatchDecision is a bounded diagnostic. Trace decisions never change history.
type BatchDecision struct {
	Message      string
	Count        int
	Trace, Pause bool
}

// WithBatchGuard consults guard at dispatch and settlement boundaries.
func WithBatchGuard(guard BatchGuard) options.Option[Runner] {
	return func(r *Runner) { r.batchGuard = guard }
}

func (t *taskRun) settleBatch(ctx context.Context) error {
	g := t.r.batchGuard
	if g == nil {
		return nil
	}
	d := g.FinishBatch(ctx)
	if d.Message == "" {
		return nil
	}
	kind := "no_progress_warning"
	switch {
	case d.Trace:
		kind = "no_progress_trace"
	case d.Pause:
		kind = "no_progress"
	}
	t.r.publishDiagnostic(ctx, t.spec, kind, d.Message, d.Count, 3, 0, nil)
	if d.Trace {
		return nil
	}
	if d.Pause {
		return fmt.Errorf("%w: %s. Send Resume to continue from this history", ErrNoProgress, d.Message)
	}
	t.messages = append(t.messages, llm.Message{Role: llm.RoleUser, Content: d.Message})
	return nil
}
