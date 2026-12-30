package session

import (
	"iter"
	"strings"

	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// planSnapshot is a redacted copy of the latest replacement published by the harness.
type planSnapshot struct {
	steps             []code.PlanStep
	completed, active int
}

func formatPlan(p code.Plan) planSnapshot {
	snapshot := planSnapshot{steps: make([]code.PlanStep, 0, len(p.Steps))}
	for _, step := range p.Steps {
		step.Text = displayText(step.Text)
		snapshot.steps = append(snapshot.steps, step)
		switch step.Status {
		case code.StepStatuses.COMPLETED:
			snapshot.completed++
		case code.StepStatuses.INPROGRESS:
			snapshot.active++
		}
	}
	return snapshot
}

// PlanSteps iterates over a captured plan replacement in harness order.
func (t *Thread) PlanSteps() iter.Seq[code.PlanStep] {
	steps := t.plan.steps
	return func(yield func(code.PlanStep) bool) {
		for _, step := range steps {
			if !yield(step) {
				return
			}
		}
	}
}

// Plan returns the latest checklist as text. Inspectors should use PlanSteps instead.
func (t *Thread) Plan() string {
	var b strings.Builder
	for step := range t.PlanSteps() {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(step.Status.String())
		b.WriteString("  ")
		b.WriteString(step.Text)
	}
	return b.String()
}

// PlanProgress reports completed steps and total steps, not an estimate of runtime.
func (t *Thread) PlanProgress() (completed, total int) { return t.plan.completed, len(t.plan.steps) }

// ActivePlanSteps reports steps explicitly marked in progress by the harness.
func (t *Thread) ActivePlanSteps() int { return t.plan.active }

// PlanActivity returns the read-only operation handles in recording order, the
// revision of the Plan view, and whether its latest settled operation failed.
func (t *Thread) PlanActivity() (ids []int, revision int, failed bool) {
	return t.planCalls, t.planRevision, t.lastPlanFailed
}
