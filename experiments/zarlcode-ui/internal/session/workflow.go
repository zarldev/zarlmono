package session

import (
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/engine"
)

// Workflow returns the effective policy, never the argument of a set_mode
// request. A session without a runner has no confirmed policy yet.
func (t *Thread) Workflow() (plan, known bool) {
	if t.live == nil {
		return false, false
	}
	return t.live.AppliedMode().Plan, true
}

// ToggleWorkflow is only for an explicit operator action. Read back the
// effective mode: read-only sessions cannot be promoted to Build.
func (t *Thread) ToggleWorkflow() {
	plan, known := t.Workflow()
	if !known {
		return
	}
	t.live.SetPlanMode(!plan)
	applied := t.live.AppliedMode()
	if applied.Plan == plan {
		t.flushReply()
		t.history = append(t.history, message{"mode", "Mode unchanged · workspace policy remains in effect"})
		return
	}
	t.workflowNotice = workflowNotice{generation: applied.Generation, byOperator: true}
}

// workflowNotice is view-only feedback about the latest applied live transition.
// The zero generation means no transition was observed by this thread.
type workflowNotice struct {
	generation uint64
	reason     string
	byOperator bool
}

// WorkflowFeedback returns the last observed change only while it matches the
// live runner's policy generation. Restored transcript evidence is not feedback.
func (t *Thread) WorkflowFeedback() (reason string, byOperator, ok bool) {
	notice := t.workflowNotice
	if notice.generation == 0 || t.live == nil || notice.generation != t.live.AppliedMode().Generation {
		return "", false, false
	}
	return notice.reason, notice.byOperator, true
}

func (t *Thread) recordMode(change engine.ModeChanged) {
	t.workflowNotice = workflowNotice{
		generation: change.Generation,
		reason:     displayText(strings.TrimSpace(change.Reason)),
	}
}
