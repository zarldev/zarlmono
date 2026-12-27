package engine

import (
	"context"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/prompts"
	"github.com/zarldev/zarlmono/zkit/agent/policy"
)

func requestDefaults(readOnly, planFirst, unattended bool) policy.RequestDefaults {
	defaults := policy.RequestDefaults{
		MutationAuthorization: policy.MutationConfirm,
		Risk:                  policy.RiskWorkspaceChange,
		Evidence:              policy.EvidenceResult,
		Confirmation:          policy.ConfirmationForMutation,
	}
	if planFirst {
		defaults.Planning = policy.PlanningRequired
	}
	if unattended && !readOnly {
		defaults.MutationAuthorization = policy.MutationAllowed
		defaults.Confirmation = policy.ConfirmationNone
	}
	if readOnly {
		defaults.Planning = policy.PlanningRequired
		defaults.MutationAuthorization = policy.MutationDenied
		defaults.Risk = policy.RiskReadOnly
		defaults.Evidence = policy.EvidenceVerification
		defaults.Confirmation = policy.ConfirmationNone
	}
	return defaults
}

// Resolve once from the admitted task, before constructing any turn resources.
// Workflow mode is a separate live restriction: entering Build may lift Plan's
// dispatch gate, but cannot lift this request's read-only authority ceiling.
func (l *LiveRunner) resolveRequestPolicy(ctx context.Context, text string) (policy.RequestPolicy, error) {
	l.mu.Lock()
	readOnly := l.readOnly
	l.mu.Unlock()
	planFirst := l.settings != nil && l.settings.PlanFirst(ctx)
	// There is no request-interpreter dependency in the engine. Nil deliberately
	// chooses deterministic host defaults, not a local free-text classifier.
	return policy.ResolveRequestText(ctx, requestDefaults(readOnly, planFirst, l.unattended), text, nil)
}

func requestPolicyForMode(request policy.RequestPolicy, plan bool) policy.RequestPolicy {
	return requestPolicyForPhase(request, workflowPhase(plan))
}

// requestPolicyForPhase projects workflow guidance onto the already-resolved
// request policy. It cannot widen request authority; manifest admission remains
// the single source of truth for concrete tool effects.
func requestPolicyForPhase(request policy.RequestPolicy, phase WorkflowPhase) policy.RequestPolicy {
	if phase.IsPlan() {
		request.Planning = policy.PlanningRequired
		request.MutationAuthorization = policy.MutationDenied
		request.Evidence = policy.EvidenceVerification
	}
	return request
}

func withRequestPolicyNotice(text string, admitted policy.RequestPolicy, plan bool, roster []promptTool) string {
	// Plan restricts dispatch temporarily. Only the admitted request can
	// establish a read-only ceiling that survives a workflow change.
	request := requestPolicyForMode(admitted, plan)
	var notice strings.Builder
	notice.WriteString("\n\nHost request policy:")
	switch request.Planning {
	case policy.PlanningRequired:
		notice.WriteString(" Planning is required before workspace changes; use update_plan.")
	case policy.PlanningRecommended:
		notice.WriteString(" Planning is recommended before execution.")
	}
	canSwitch := prompts.HasTool(roster, ToolNameSetMode.String())
	switch {
	case admitted.MutationAuthorization == policy.MutationDenied:
		notice.WriteString(" Workspace mutation is not authorized. This task has an inherited read-only ceiling. Stay in Plan.")
	case plan:
		notice.WriteString(" Workspace mutation is blocked while in Plan.")
		if canSwitch {
			notice.WriteString(` For authorized implementation, call set_mode with mode="build" and a short reason once investigation is sufficient, then continue automatically. Stay in Plan for review or plan-only requests.`)
		}
	default:
		if canSwitch {
			notice.WriteString(` For substantial investigation or redesign, call set_mode with mode="plan" and a short reason before exploring. A progress checklist does not switch workflows.`)
		}
		if request.MutationAuthorization == policy.MutationConfirm || request.Confirmation == policy.ConfirmationForMutation {
			notice.WriteString(" Obtain confirmation for workspace mutations as required by the host approval workflow.")
		}
	}
	if request.Confirmation == policy.ConfirmationAlways {
		notice.WriteString(" Obtain confirmation before tool execution.")
	}
	if request.Evidence >= policy.EvidenceVerification {
		notice.WriteString(" Verify changes before completion, or explain why no executable check applies and report unresolved failures.")
	} else if request.Evidence >= policy.EvidenceResult {
		notice.WriteString(" Report results and limitations. Verify code changes before completion, or explain why no executable check applies.")
	}
	return text + notice.String()
}
