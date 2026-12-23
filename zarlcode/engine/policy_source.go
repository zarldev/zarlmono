package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"iter"
	"reflect"

	"github.com/zarldev/zarlmono/zkit/agent/hitl"
	"github.com/zarldev/zarlmono/zkit/agent/policy"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

type requestPolicySource struct {
	inner  tools.Source
	policy func() policy.RequestPolicy
}

func newRequestPolicySource(inner tools.Source, resolve func() policy.RequestPolicy) tools.Source {
	return &requestPolicySource{inner: inner, policy: resolve}
}

func (s *requestPolicySource) Tools(ctx context.Context) iter.Seq[tools.Tool] {
	return s.inner.Tools(ctx)
}

func (s *requestPolicySource) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	_, boundCall, _, _, err := admitRequestTool(ctx, s.inner, call, s.policy)
	if err != nil {
		return nil, err
	}
	return s.inner.Execute(ctx, boundCall)
}

func (s *requestPolicySource) ForgetTask(id taskscope.ID) {
	if forgetter, ok := s.inner.(interface{ ForgetTask(taskscope.ID) }); ok {
		forgetter.ForgetTask(id)
	}
}

type policyToolSource struct {
	inner   tools.Iterable
	policy  func() policy.RequestPolicy
	approve hitl.Policy
}

// NewPolicyToolSource dispatches concrete tools from a live registry view under
// request and task policy. Confirmation remains descriptive unless an approval
// policy is supplied with NewApprovedPolicyToolSource.
func NewPolicyToolSource(inner tools.Iterable, resolve func() policy.RequestPolicy) *policyToolSource {
	return NewApprovedPolicyToolSource(inner, resolve, nil)
}

// NewApprovedPolicyToolSource adds exact-operation approval after manifest
// admission and before the concrete tool executes.
func NewApprovedPolicyToolSource(inner tools.Iterable, resolve func() policy.RequestPolicy, approve hitl.Policy) *policyToolSource {
	return &policyToolSource{inner: inner, policy: resolve, approve: approve}
}

// Tools preserves the leaf definitions and their metadata without filtering schemas.
func (s *policyToolSource) Tools(ctx context.Context) iter.Seq[tools.Tool] {
	return s.inner.Tools(ctx)
}

func (s *policyToolSource) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	tool, boundCall, registrationID, hasRegistrationID, err := admitRequestTool(ctx, s.inner, call, s.policy)
	if err != nil {
		return nil, err
	}
	use := tools.ToolUsageFromContext(ctx)
	if s.approve != nil && requestRequiresConfirmation(tool.Definition(), s.policy, use) {
		if err := approveExactTool(ctx, s.inner, tool, boundCall, use, registrationID, hasRegistrationID, s.approve); err != nil {
			return nil, err
		}
	}
	return tool.Execute(ctx, boundCall)
}

// ForgetTask forwards cleanup to the owner of the underlying registry view.
func (s *policyToolSource) ForgetTask(id taskscope.ID) {
	if forgetter, ok := s.inner.(interface{ ForgetTask(taskscope.ID) }); ok {
		forgetter.ForgetTask(id)
	}
}

func admitRequestTool(ctx context.Context, source tools.Iterable, call tools.ToolCall, request func() policy.RequestPolicy) (tools.Tool, tools.ToolCall, uint64, bool, error) {
	boundCall := call
	boundCall.Arguments = tools.CloneParameters(call.Arguments)
	if registry, ok := source.(interface {
		ToolRegistration(tools.ToolName) (tools.Tool, uint64, bool)
	}); ok {
		tool, registrationID, found := registry.ToolRegistration(call.ToolName)
		if !found {
			return nil, tools.ToolCall{}, 0, false, tools.NotFound(call.ToolName.String(), "tool not found")
		}
		if err := admitConcreteTool(ctx, tool, call, request); err != nil {
			return nil, tools.ToolCall{}, 0, false, err
		}
		return tool, boundCall, registrationID, true, nil
	}
	for tool := range source.Tools(ctx) {
		if tool.Definition().Name != call.ToolName {
			continue
		}
		if err := admitConcreteTool(ctx, tool, call, request); err != nil {
			return nil, tools.ToolCall{}, 0, false, err
		}
		return tool, boundCall, 0, false, nil
	}
	return nil, tools.ToolCall{}, 0, false, tools.NotFound(call.ToolName.String(), "tool not found")
}

func admitConcreteTool(ctx context.Context, tool tools.Tool, call tools.ToolCall, request func() policy.RequestPolicy) error {
	spec := tool.Definition()
	if gate := tools.ToolGateFrom(ctx); gate != nil && !gate(spec) {
		return tools.NotFound(call.ToolName.String(), "tool is not available to this task")
	}
	manifest := spec.Manifest
	use := tools.ToolUsageFromContext(ctx)
	if use == tools.ToolUsages.DIRECT {
		manifest = spec.DirectOnly()
	}
	resolved := policy.ResolveToolForUse(manifest, spec, request(), policy.ToolNarrowing{}, use)
	if !resolved.Allowed && !planArtifactAllowed(spec, request()) {
		return tools.Permission(call.ToolName.String(), "tool is denied by the current request policy")
	}
	return nil
}

func requestRequiresConfirmation(spec tools.ToolSpec, resolve func() policy.RequestPolicy, use tools.ToolUsage) bool {
	manifest := spec.Manifest
	if use == tools.ToolUsages.DIRECT {
		manifest = spec.DirectOnly()
	}
	return policy.ResolveToolForUse(manifest, spec, resolve(), policy.ToolNarrowing{}, use).RequiresConfirmation
}

func approveExactTool(ctx context.Context, source tools.Iterable, admitted tools.Tool, call tools.ToolCall, use tools.ToolUsage, registrationID uint64, hasRegistrationID bool, approve hitl.Policy) error {
	if approve == nil {
		return tools.Permission(call.ToolName.String(), "tool requires approval and no approval policy is configured")
	}
	spec := admitted.Definition()
	if !hasRegistrationID {
		registrationID, hasRegistrationID = currentRegistrationID(source, spec.Name)
	}
	requestID := exactApprovalID(ctx, admitted, spec, call, use, registrationID, hasRegistrationID)
	risk := hitl.RiskMedium
	if spec.Manifest.Effect != "" || spec.AffectsWorkspace {
		risk = hitl.RiskHigh
	}
	review, decided, err := approve.Review(ctx, hitl.Request{
		ID:      hitl.RequestID(requestID),
		RunID:   string(taskscope.IDFrom(ctx)),
		Action:  spec.Name.String(),
		Summary: fmt.Sprintf("execute %s (%s)", spec.Name, use),
		Payload: map[string]any{"operation": requestID, "tool": spec.Name.String(), "use": use.String(), "arguments": tools.CloneParameters(call.Arguments)},
		Risk:    risk,
	})
	if err != nil {
		return fmt.Errorf("review tool operation: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !decided || review.RequestID != hitl.RequestID(requestID) || review.Decision != hitl.DecisionApprove {
		return tools.Permission(call.ToolName.String(), "tool approval was not granted")
	}
	if hasRegistrationID {
		if current, ok := currentRegistrationID(source, spec.Name); !ok || current != registrationID {
			return tools.Permission(call.ToolName.String(), "tool registration changed while approval was pending")
		}
		return nil
	}
	for candidate := range source.Tools(ctx) {
		if candidate.Definition().Name == call.ToolName && sameToolRegistration(candidate, admitted) {
			return nil
		}
	}
	return tools.Permission(call.ToolName.String(), "tool registration changed while approval was pending")
}

func currentRegistrationID(source tools.Iterable, name tools.ToolName) (uint64, bool) {
	if registry, ok := source.(interface {
		RegistrationID(tools.ToolName) (uint64, bool)
	}); ok {
		return registry.RegistrationID(name)
	}
	return 0, false
}

func exactApprovalID(ctx context.Context, tool tools.Tool, spec tools.ToolSpec, call tools.ToolCall, use tools.ToolUsage, registrationID uint64, hasRegistrationID bool) string {
	arguments, _ := json.Marshal(tools.CloneParameters(call.Arguments))
	identity := reflect.TypeOf(tool).String()
	if hasRegistrationID {
		identity = fmt.Sprintf("registration:%d", registrationID)
	}
	value := reflect.ValueOf(tool)
	if !hasRegistrationID && value.IsValid() && value.Kind() == reflect.Pointer {
		identity = fmt.Sprintf("%s:%x", identity, value.Pointer())
	}
	payload := fmt.Sprintf("%s|%s|%s|%s|%s|%s", taskscope.IDFrom(ctx), use, identity, spec.Name, arguments, call.ID)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func sameToolRegistration(a, b tools.Tool) bool {
	av, bv := reflect.ValueOf(a), reflect.ValueOf(b)
	if !av.IsValid() || !bv.IsValid() || av.Type() != bv.Type() {
		return false
	}
	if av.Kind() == reflect.Pointer || av.Kind() == reflect.Map || av.Kind() == reflect.Slice || av.Kind() == reflect.Func {
		return av.Pointer() == bv.Pointer()
	}
	if av.Type().Comparable() {
		return av.Interface() == bv.Interface()
	}
	return false
}

func planArtifactAllowed(spec tools.ToolSpec, request policy.RequestPolicy) bool {
	if request.MutationAuthorization != policy.MutationDenied || (spec.Name != "save_plan" && spec.Name != "save_plan_append") {
		return false
	}
	paths := spec.WorkspaceScope.Paths(nil)
	if spec.Access() != tools.WorkspaceAccesses.WRITE || spec.ChangesWorkspace() || len(paths) != 1 || paths[0] != ".zarlcode/plans" {
		return false
	}
	return spec.Manifest.Has(tools.ToolKinds.PLANNING) && spec.Manifest.Has(tools.ToolKinds.MUTATION)
}

type approvalBoundarySource struct {
	inner   tools.Source
	policy  func() policy.RequestPolicy
	approve hitl.Policy
	name    tools.ToolName
}

func newApprovalBoundarySource(inner tools.Source, resolve func() policy.RequestPolicy, approve hitl.Policy, name tools.ToolName) tools.Source {
	return &approvalBoundarySource{inner: inner, policy: resolve, approve: approve, name: name}
}

func (s *approvalBoundarySource) Tools(ctx context.Context) iter.Seq[tools.Tool] {
	return s.inner.Tools(ctx)
}

func (s *approvalBoundarySource) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	if call.ToolName != s.name || s.approve == nil {
		return s.inner.Execute(ctx, call)
	}
	tool, boundCall, registrationID, hasRegistrationID, err := admitRequestTool(ctx, s.inner, call, s.policy)
	if err != nil {
		return nil, err
	}
	use := tools.ToolUsageFromContext(ctx)
	request := s.policy()
	requires := requestRequiresConfirmation(tool.Definition(), s.policy, use)
	// The interpreter is a composite capability: its script can select a
	// mutating nested tool after this boundary. In guarded mode, require one
	// outer review before interpretation; nested calls still receive their own
	// leaf admission. Explicit unattended mode resolves ConfirmationNone and
	// never reaches this source with an approval requirement.
	if request.MutationAuthorization == policy.MutationConfirm || request.Confirmation == policy.ConfirmationAlways {
		requires = true
	}
	if requires {
		if err := approveExactTool(ctx, s.inner, tool, boundCall, use, registrationID, hasRegistrationID, s.approve); err != nil {
			return nil, err
		}
	}
	return s.inner.Execute(ctx, boundCall)
}

func (s *approvalBoundarySource) ForgetTask(id taskscope.ID) {
	if forgetter, ok := s.inner.(interface{ ForgetTask(taskscope.ID) }); ok {
		forgetter.ForgetTask(id)
	}
}
