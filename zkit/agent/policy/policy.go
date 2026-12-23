package policy

import (
	"context"
	"fmt"
	"slices"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

// PlanningRequirement describes how much planning a request requires before
// execution. It is host policy, not model authority.
type PlanningRequirement uint8

const (
	PlanningOptional PlanningRequirement = iota
	PlanningRecommended
	PlanningRequired
)

// MutationAuthorization is the host's authority for workspace-changing tools.
type MutationAuthorization uint8

const (
	MutationDenied MutationAuthorization = iota
	MutationConfirm
	MutationAllowed
)

// RiskLevel is an ordered estimate used to conservatively combine request
// interpretation with host defaults.
type RiskLevel uint8

const (
	RiskUnspecified RiskLevel = iota
	RiskReadOnly
	RiskWorkspaceChange
	RiskExternalEffect
)

// EvidenceRequirement describes the minimum evidence expected before a task is
// considered complete.
type EvidenceRequirement uint8

const (
	EvidenceNone EvidenceRequirement = iota
	EvidenceResult
	EvidenceVerification
)

// ConfirmationRequirement describes when the host must obtain confirmation.
type ConfirmationRequirement uint8

const (
	ConfirmationNone ConfirmationRequirement = iota
	ConfirmationForMutation
	ConfirmationAlways
)

// RequestProposal is an untrusted interpretation of a user request. It may
// increase planning, risk, evidence, or confirmation requirements, but it never
// grants tool authority or changes the host's mutation authorization.
type RequestProposal struct {
	Planning     PlanningRequirement
	Mutation     bool
	Risk         RiskLevel
	Evidence     EvidenceRequirement
	Confirmation ConfirmationRequirement
}

// RequestInterpreter proposes typed request understanding from raw user text.
// Its output is untrusted and never bypasses host-owned defaults or authority.
type RequestInterpreter interface {
	Propose(context.Context, string) (RequestProposal, error)
}

// ResolveRequestText resolves an optional interpreter proposal against host-owned
// defaults. A nil interpreter selects deterministic defaults and does not parse
// raw text locally. Interpreter failures are returned so the host can retry or
// deliberately fall back to those defaults.
func ResolveRequestText(ctx context.Context, defaults RequestDefaults, text string, interpreter RequestInterpreter) (RequestPolicy, error) {
	if interpreter == nil {
		return ResolveRequest(defaults, RequestProposal{}), nil
	}
	proposal, err := interpreter.Propose(ctx, text)
	if err != nil {
		return RequestPolicy{}, fmt.Errorf("interpret request: %w", err)
	}
	return ResolveRequest(defaults, proposal), nil
}

// RequestDefaults are host-owned constraints used to resolve a proposal.
type RequestDefaults struct {
	Planning              PlanningRequirement
	MutationAuthorization MutationAuthorization
	Risk                  RiskLevel
	Evidence              EvidenceRequirement
	Confirmation          ConfirmationRequirement
}

// RequestPolicy is the validated, host-owned result of request interpretation.
type RequestPolicy struct {
	Planning              PlanningRequirement
	MutationIntent        bool
	MutationAuthorization MutationAuthorization
	Risk                  RiskLevel
	Evidence              EvidenceRequirement
	Confirmation          ConfirmationRequirement
}

// ResolveRequest clamps an untrusted proposal against host-owned defaults. The
// proposal can make execution more cautious, never more authoritative.
func ResolveRequest(defaults RequestDefaults, proposal RequestProposal) RequestPolicy {
	return RequestPolicy{
		Planning:              maxPlanning(defaults.Planning, proposal.Planning),
		MutationIntent:        proposal.Mutation,
		MutationAuthorization: normalizeMutation(defaults.MutationAuthorization),
		Risk:                  maxRisk(defaults.Risk, proposal.Risk),
		Evidence:              maxEvidence(defaults.Evidence, proposal.Evidence),
		Confirmation:          maxConfirmation(defaults.Confirmation, proposal.Confirmation),
	}
}

// ToolNarrowing is a host-owned restriction applied after a manifest ceiling.
// Empty fields are unconstrained; no field grants a capability absent from the
// manifest.
type ToolNarrowing struct {
	RequireUses    []tools.ToolUsage
	RequireKinds   []tools.ToolKind
	ExcludeKinds   []tools.ToolKind
	AllowEffects   []tools.EffectKind
	ExcludeEffects []tools.EffectKind
}

// Clone returns an independently owned narrowing policy.
func (n ToolNarrowing) Clone() ToolNarrowing {
	n.RequireUses = slices.Clone(n.RequireUses)
	n.RequireKinds = slices.Clone(n.RequireKinds)
	n.ExcludeKinds = slices.Clone(n.ExcludeKinds)
	n.AllowEffects = slices.Clone(n.AllowEffects)
	n.ExcludeEffects = slices.Clone(n.ExcludeEffects)
	return n
}

// Allows reports whether a manifest survives the host-owned narrowing policy.
func (n ToolNarrowing) Allows(manifest tools.ToolManifest) bool {
	for _, use := range n.RequireUses {
		if !manifest.Allows(use) {
			return false
		}
	}
	for _, kind := range n.RequireKinds {
		if !manifest.Has(kind) {
			return false
		}
	}
	for _, kind := range n.ExcludeKinds {
		if manifest.Has(kind) {
			return false
		}
	}
	if len(n.AllowEffects) > 0 && !slices.Contains(n.AllowEffects, manifest.Effect) {
		return false
	}
	if slices.Contains(n.ExcludeEffects, manifest.Effect) {
		return false
	}
	return true
}

// ToolPolicy is the resolved, immutable decision used to advertise and
// dispatch one tool for one request.
type ToolPolicy struct {
	Manifest             tools.ToolManifest
	Request              RequestPolicy
	Narrowing            ToolNarrowing
	Allowed              bool
	RequiresConfirmation bool
}

func ResolveTool(manifest tools.ToolManifest, request RequestPolicy, narrowing ToolNarrowing) ToolPolicy {
	return resolveTool(manifest, tools.ToolSpec{}, request, narrowing, tools.ToolUsages.DIRECT, false)
}

// ResolveToolForUse resolves one concrete tool definition for a requested
// execution path. The requested use and the definition's workspace metadata are
// both host-owned inputs; neither can be supplied by the model.
func ResolveToolForUse(manifest tools.ToolManifest, spec tools.ToolSpec, request RequestPolicy, narrowing ToolNarrowing, use tools.ToolUsage) ToolPolicy {
	return resolveTool(manifest, spec, request, narrowing, use, true)
}

// ResolveToolSpec resolves host authority for a concrete definition without
// selecting an execution path. Sources use this at their dispatch boundary;
// the source itself remains responsible for direct versus nested exposure.
func ResolveToolSpec(manifest tools.ToolManifest, spec tools.ToolSpec, request RequestPolicy, narrowing ToolNarrowing) ToolPolicy {
	return resolveTool(manifest, spec, request, narrowing, tools.ToolUsages.DIRECT, false)
}

func resolveTool(manifest tools.ToolManifest, spec tools.ToolSpec, request RequestPolicy, narrowing ToolNarrowing, use tools.ToolUsage, checkUse bool) ToolPolicy {
	manifest = manifest.Clone()
	narrowing = narrowing.Clone()
	allowed := narrowing.Allows(manifest)
	if checkUse {
		allowed = allowed && manifest.Allows(use)
	}
	mutation := spec.ChangesWorkspace() || spec.Access() == tools.WorkspaceAccesses.WRITE || manifest.Effect != "" || manifest.Has(tools.ToolKinds.MUTATION)
	if mutation && request.MutationAuthorization == MutationDenied {
		allowed = false
	}
	if !allowed {
		manifest.Exposure = tools.Exposure{}
		manifest.Nested = false
		manifest.Call = false
		manifest.Batch = false
	}
	return ToolPolicy{
		Manifest:             manifest,
		Request:              request,
		Narrowing:            narrowing,
		Allowed:              allowed,
		RequiresConfirmation: allowed && ((request.Confirmation == ConfirmationAlways && (!mutation || request.MutationAuthorization != MutationDenied)) || (mutation && request.MutationAuthorization != MutationDenied && (request.MutationAuthorization == MutationConfirm || request.Confirmation == ConfirmationForMutation))),
	}
}
func normalizeMutation(value MutationAuthorization) MutationAuthorization {
	if value > MutationAllowed {
		return MutationDenied
	}
	return value
}

func maxPlanning(a, b PlanningRequirement) PlanningRequirement {
	if a > PlanningRequired {
		a = PlanningRequired
	}
	if b > PlanningRequired {
		b = PlanningRequired
	}
	if b > a {
		return b
	}
	return a
}

func maxRisk(a, b RiskLevel) RiskLevel {
	if a > RiskExternalEffect {
		a = RiskExternalEffect
	}
	if b > RiskExternalEffect {
		b = RiskExternalEffect
	}
	if b > a {
		return b
	}
	return a
}

func maxEvidence(a, b EvidenceRequirement) EvidenceRequirement {
	if a > EvidenceVerification {
		a = EvidenceVerification
	}
	if b > EvidenceVerification {
		b = EvidenceVerification
	}
	if b > a {
		return b
	}
	return a
}

func maxConfirmation(a, b ConfirmationRequirement) ConfirmationRequirement {
	if a > ConfirmationAlways {
		a = ConfirmationAlways
	}
	if b > ConfirmationAlways {
		b = ConfirmationAlways
	}
	if b > a {
		return b
	}
	return a
}
