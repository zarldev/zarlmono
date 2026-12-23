package engine_test

import (
	"context"
	"iter"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/agent/hitl"
	"github.com/zarldev/zarlmono/zkit/agent/policy"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

type policyDispatchTool struct {
	spec tools.ToolSpec
	run  func(context.Context, tools.ToolCall) (*tools.ToolResult, error)
}

func (t policyDispatchTool) Definition() tools.ToolSpec { return t.spec }
func (t policyDispatchTool) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	return t.run(ctx, call)
}

func policyMarkerTool(spec tools.ToolSpec, executions *int) tools.Tool {
	return &policyDispatchTool{spec: spec, run: func(_ context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
		*executions += 1
		return tools.Success(call.ID, "executed"), nil
	}}
}

func TestPolicyToolSourceDispatchAuthority(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		spec tools.ToolSpec
		use  tools.ToolUsage
		kind tools.Kind
	}{
		{name: "zero manifest is direct only", spec: tools.ToolSpec{Name: "probe"}},
		{name: "read manifest falls back to direct", spec: tools.ToolSpec{Name: "probe", Manifest: tools.ReadManifest(tools.ToolKinds.FILESYSTEM)}},
		{name: "nested read", spec: tools.ToolSpec{Name: "probe", Manifest: tools.ReadManifest(tools.ToolKinds.FILESYSTEM)}, use: tools.ToolUsages.SINGLE},
		{name: "zero manifest cannot nest", spec: tools.ToolSpec{Name: "probe"}, use: tools.ToolUsages.SINGLE, kind: tools.Kinds.PERMISSION},
		{name: "mutation flag", spec: tools.ToolSpec{Name: "probe", Mutates: true}, kind: tools.Kinds.PERMISSION},
		{name: "workspace effect", spec: tools.ToolSpec{Name: "probe", AffectsWorkspace: true}, kind: tools.Kinds.PERMISSION},
		{name: "write access", spec: tools.ToolSpec{Name: "probe", WorkspaceAccess: tools.WorkspaceAccesses.WRITE}, kind: tools.Kinds.PERMISSION},
		{name: "manifest mutation", spec: tools.ToolSpec{Name: "probe", Manifest: tools.DirectManifest(tools.ToolKinds.MUTATION)}, kind: tools.Kinds.PERMISSION},
		{name: "manifest effect", spec: tools.ToolSpec{Name: "probe", Manifest: tools.ToolManifest{Effect: tools.EffectProcess}}, kind: tools.Kinds.PERMISSION},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			executions := 0
			reg := tools.NewRegistry(policyMarkerTool(tc.spec, &executions))
			source := engine.NewPolicyToolSource(reg, func() policy.RequestPolicy {
				return policy.RequestPolicy{MutationAuthorization: policy.MutationDenied}
			})
			ctx := tools.ContextWithToolUsage(t.Context(), tc.use)
			result, err := source.Execute(ctx, tools.ToolCall{ID: "call", ToolName: "probe"})
			if tc.kind.IsValid() && tc.kind != tools.Kinds.UNKNOWN {
				if tools.KindOf(err) != tc.kind || result != nil || executions != 0 {
					t.Fatalf("result=%+v err=%v executions=%d, want %s without execution", result, err, executions, tc.kind)
				}
			} else if err != nil || result == nil || !result.Success || executions != 1 {
				t.Fatalf("result=%+v err=%v executions=%d, want one successful execution", result, err, executions)
			}
		})
	}
}

func TestPolicyToolSourceLateAndReplacedRegistration(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	authority := policy.RequestPolicy{MutationAuthorization: policy.MutationDenied}
	source := engine.NewPolicyToolSource(reg, func() policy.RequestPolicy { return authority })
	call := tools.ToolCall{ID: "late", ToolName: "late"}
	if result, err := source.Execute(t.Context(), call); result != nil || tools.KindOf(err) != tools.Kinds.NOTFOUND {
		t.Fatalf("unregistered result=%+v err=%v", result, err)
	}
	executions := 0
	if err := reg.Register(policyMarkerTool(tools.ToolSpec{Name: "late"}, &executions)); err != nil {
		t.Fatal(err)
	}
	if result, err := source.Execute(t.Context(), call); err != nil || !result.Success || executions != 1 {
		t.Fatalf("late read result=%+v err=%v executions=%d", result, err, executions)
	}
	if err := reg.Register(policyMarkerTool(tools.ToolSpec{Name: "late", Mutates: true}, &executions)); err != nil {
		t.Fatal(err)
	}
	if result, err := source.Execute(t.Context(), call); result != nil || tools.KindOf(err) != tools.Kinds.PERMISSION || executions != 1 {
		t.Fatalf("replacement result=%+v err=%v executions=%d", result, err, executions)
	}
	// Confirmation remains descriptive in this slice, not a new execution gate.
	authority.MutationAuthorization = policy.MutationConfirm
	authority.Confirmation = policy.ConfirmationAlways
	if result, err := source.Execute(t.Context(), call); err != nil || result == nil || !result.Success || executions != 2 {
		t.Fatalf("confirmation result=%+v err=%v executions=%d", result, err, executions)
	}
	reg.Unregister("late")
	if result, err := source.Execute(t.Context(), call); result != nil || tools.KindOf(err) != tools.Kinds.NOTFOUND {
		t.Fatalf("removed result=%+v err=%v", result, err)
	}
}

func TestPolicyToolSourceExecutesAdmittedImplementation(t *testing.T) {
	t.Parallel()
	originalRuns, replacementRuns := 0, 0
	reg := tools.NewRegistry(policyMarkerTool(tools.ToolSpec{Name: "probe"}, &originalRuns))
	replacement := policyMarkerTool(tools.ToolSpec{Name: "probe", Mutates: true}, &replacementRuns)
	source := engine.NewPolicyToolSource(reg, func() policy.RequestPolicy {
		// Replacement after the tool definition was resolved must not swap the
		// admitted read for a different, mutating implementation.
		if err := reg.Register(replacement); err != nil {
			t.Fatal(err)
		}
		return policy.RequestPolicy{MutationAuthorization: policy.MutationDenied}
	})
	call := tools.ToolCall{ToolName: "probe"}
	if result, err := source.Execute(t.Context(), call); err != nil || !result.Success || originalRuns != 1 || replacementRuns != 0 {
		t.Fatalf("bound execution result=%+v err=%v original=%d replacement=%d", result, err, originalRuns, replacementRuns)
	}
	if result, err := source.Execute(t.Context(), call); result != nil || tools.KindOf(err) != tools.Kinds.PERMISSION || replacementRuns != 0 {
		t.Fatalf("replacement result=%+v err=%v replacement=%d", result, err, replacementRuns)
	}
}

type policyDispatchGuard struct {
	before func() error
	posts  int
}

func (*policyDispatchGuard) Name() string                                   { return "dispatch-test" }
func (g *policyDispatchGuard) Before(context.Context, tools.ToolCall) error { return g.before() }
func (g *policyDispatchGuard) Inspect(context.Context, tools.ToolCall, *tools.ToolResult, error) error {
	g.posts++
	return nil
}

func TestPolicyToolSourceRechecksTaskGateAfterGuardrails(t *testing.T) {
	t.Parallel()
	executions := 0
	reg := tools.NewRegistry(policyMarkerTool(tools.ToolSpec{Name: "probe"}, &executions))
	leaf := engine.NewPolicyToolSource(reg, func() policy.RequestPolicy {
		return policy.RequestPolicy{MutationAuthorization: policy.MutationAllowed}
	})
	guard := &policyDispatchGuard{before: func() error {
		return reg.Register(policyMarkerTool(tools.ToolSpec{Name: "probe", Mutates: true}, &executions))
	}}
	source := guardrails.NewGuardedSource(leaf, guard)
	ctx := tools.WithToolGate(t.Context(), func(spec tools.ToolSpec) bool { return !spec.ChangesWorkspace() })
	if result, err := source.Execute(ctx, tools.ToolCall{ToolName: "probe"}); result != nil || tools.KindOf(err) != tools.Kinds.NOTFOUND || executions != 0 || guard.posts != 1 {
		t.Fatalf("replacement result=%+v err=%v executions=%d post-guards=%d", result, err, executions, guard.posts)
	}
	// Pre-call rejection must still prevent leaf dispatch entirely.
	guard.before = func() error { return tools.Permission("guard", "blocked") }
	if result, err := source.Execute(t.Context(), tools.ToolCall{ToolName: "probe"}); err != nil || result == nil || result.Success || tools.KindOf(result.Err) != tools.Kinds.PERMISSION || executions != 0 || guard.posts != 1 {
		t.Fatalf("guard rejection result=%+v err=%v executions=%d post-guards=%d", result, err, executions, guard.posts)
	}
}

type hiddenPolicyRegistry struct {
	forgotten  []taskscope.ID
	dispatched bool
}

func (*hiddenPolicyRegistry) Tools(context.Context) iter.Seq[tools.Tool] {
	return func(func(tools.Tool) bool) {}
}
func (r *hiddenPolicyRegistry) Execute(_ context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	r.dispatched = true
	return tools.Success(call.ID, "hidden dispatch"), nil
}
func (r *hiddenPolicyRegistry) ForgetTask(id taskscope.ID) { r.forgotten = append(r.forgotten, id) }

func TestPolicyToolSourceUnknownNamesFailClosedAndForwardCleanup(t *testing.T) {
	t.Parallel()
	reg := &hiddenPolicyRegistry{}
	source := engine.NewPolicyToolSource(reg, func() policy.RequestPolicy {
		t.Fatal("unresolved tool must not reach policy resolution")
		return policy.RequestPolicy{}
	})
	for _, name := range []tools.ToolName{"forged", "", "read"} {
		result, err := source.Execute(t.Context(), tools.ToolCall{ToolName: name})
		if result != nil || tools.KindOf(err) != tools.Kinds.NOTFOUND || reg.dispatched {
			t.Fatalf("name=%q result=%+v err=%v dispatched=%t", name, result, err, reg.dispatched)
		}
	}
	source.ForgetTask("task")
	if !slices.Equal(reg.forgotten, []taskscope.ID{"task"}) {
		t.Fatalf("forgotten=%v", reg.forgotten)
	}
}

func TestPolicyDispatchDisabledAndForgedTools(t *testing.T) {
	for _, program := range []string{"off", "on"} {
		t.Run("program="+program, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			settings := newMCPSettings(t)
			for _, key := range []string{prefs.KeyEnableWeb, prefs.KeyEnableMCP, prefs.KeyEnableComputer, prefs.KeyEnableBackground} {
				setMCPSetting(t, settings, key, "off")
			}
			setMCPSetting(t, settings, prefs.KeyProgrammaticTools, program)
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "marker.txt"), []byte("direct-read-marker"), 0o600); err != nil {
				t.Fatal(err)
			}
			names := []string{"forged_tool", "web_fetch", "mcp_connect", "computer_observe", "bash_output"}
			if program == "off" {
				names = append(names, "program")
			}
			requests := 0
			provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
				requests++
				if requests == 1 {
					var calls []llm.ToolCall
					for _, name := range names {
						if requestHasTool(req, name) {
							t.Errorf("disabled/forged tool advertised: %s", name)
						}
						calls = append(calls, namedModeCall(name, name, `{}`))
					}
					if program == "off" {
						calls = append(calls, namedModeCall("read", "read", `{"path":"marker.txt"}`))
					} else {
						calls = append(calls, namedModeCall("nested", "program", `{"script":"emit(call('forged_tool', {}))"}`))
					}
					return modeCalls(calls...)
				}
				for _, name := range names {
					if result := modeResult(req.Messages, name); !strings.Contains(result, "not_found") {
						t.Errorf("disabled/forged %s result=%q", name, result)
					}
				}
				if program == "off" {
					if result := modeResult(req.Messages, "read"); !strings.Contains(result, "direct-read-marker") {
						t.Errorf("direct read with program disabled=%q", result)
					}
				} else if result := modeResult(req.Messages, "nested"); !strings.Contains(result, "not_found") {
					t.Errorf("nested forged call=%q", result)
				}
				return modeCalls()
			})
			live := modeLive(t, root, provider, engine.WithSettings(settings))
			live.SetPlanMode(false)
			if err := live.RunTurn(t.Context(), "inspect the available tools"); err != nil {
				t.Fatal(err)
			}
			if requests != 2 {
				t.Fatalf("provider requests=%d, want 2", requests)
			}
		})
	}
}

func TestPolicyDispatchCompositeMissingTool(t *testing.T) {
	t.Parallel()
	// A tool can disappear between outer admission and composite routing.
	// Missing routes must retain the same typed absence as leaf dispatch.
	source := engine.ComposeSources(tools.NewRegistry(), tools.NewRegistry())
	result, err := source.Execute(t.Context(), tools.ToolCall{ToolName: "removed"})
	if result != nil || tools.KindOf(err) != tools.Kinds.NOTFOUND {
		t.Fatalf("missing route result=%+v err=%v", result, err)
	}
}

func TestApprovedPolicyToolSourceBindsDecisionToOperationAndRegistration(t *testing.T) {
	var executions int
	reg := tools.NewRegistry(policyMarkerTool(tools.ToolSpec{Name: "write", Mutates: true}, &executions))
	var review hitl.Request
	approve := hitl.PolicyFunc(func(_ context.Context, req hitl.Request) (hitl.Review, bool, error) {
		review = req
		return hitl.Review{RequestID: req.ID, Decision: hitl.DecisionApprove}, true, nil
	})
	source := engine.NewApprovedPolicyToolSource(reg, func() policy.RequestPolicy {
		return policy.RequestPolicy{MutationAuthorization: policy.MutationConfirm}
	}, approve)
	result, err := source.Execute(tools.ContextWithToolUsage(t.Context(), tools.ToolUsages.DIRECT), tools.ToolCall{
		ID: "call", ToolName: "write", Arguments: tools.ToolParameters{"path": "fixture.go"},
	})
	if err != nil || result == nil || !result.Success || executions != 1 || review.ID == "" {
		t.Fatalf("result=%+v err=%v executions=%d review=%+v", result, err, executions, review)
	}
	if got := review.Payload["arguments"]; !reflect.DeepEqual(got, tools.ToolParameters{"path": "fixture.go"}) {
		t.Fatalf("approval arguments=%#v, want cloned call arguments", got)
	}

	if err := reg.Register(policyMarkerTool(tools.ToolSpec{Name: "replace", Mutates: true}, &executions)); err != nil {
		t.Fatal(err)
	}
	approveReplacement := hitl.PolicyFunc(func(_ context.Context, req hitl.Request) (hitl.Review, bool, error) {
		if err := reg.Register(policyMarkerTool(tools.ToolSpec{Name: "replace", Mutates: true}, &executions)); err != nil {
			t.Fatal(err)
		}
		return hitl.Review{RequestID: req.ID, Decision: hitl.DecisionApprove}, true, nil
	})
	replaced := engine.NewApprovedPolicyToolSource(reg, func() policy.RequestPolicy {
		return policy.RequestPolicy{MutationAuthorization: policy.MutationConfirm}
	}, approveReplacement)
	result, err = replaced.Execute(t.Context(), tools.ToolCall{ID: "replace", ToolName: "replace"})
	if result != nil || tools.KindOf(err) != tools.Kinds.PERMISSION || executions != 1 {
		t.Fatalf("replacement result=%+v err=%v executions=%d", result, err, executions)
	}
}
