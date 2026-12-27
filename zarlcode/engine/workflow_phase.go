package engine

// WorkflowPhase describes the host-owned phase of a root task. It is separate
// from tool capabilities and delegated profile ceilings: phases provide prompt
// and completion guidance, while manifest admission remains authoritative.
type WorkflowPhase uint8

const (
	// WorkflowExecute is the normal implementation phase.
	WorkflowExecute WorkflowPhase = iota
	// WorkflowPlan is the inspect-and-plan phase. Its workspace restriction is
	// applied by the admission pipeline, not by individual tool implementations.
	WorkflowPlan
)

// IsPlan reports whether the phase is the planning phase.
func (p WorkflowPhase) IsPlan() bool { return p == WorkflowPlan }

func workflowPhase(plan bool) WorkflowPhase {
	if plan {
		return WorkflowPlan
	}
	return WorkflowExecute
}
