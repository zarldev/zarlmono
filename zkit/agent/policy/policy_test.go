package policy_test

import (
	"context"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/policy"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestResolveRequestCannotGrantAuthority(t *testing.T) {
	resolved := policy.ResolveRequest(
		policy.RequestDefaults{
			Planning:              policy.PlanningRecommended,
			MutationAuthorization: policy.MutationDenied,
			Risk:                  policy.RiskReadOnly,
			Evidence:              policy.EvidenceResult,
			Confirmation:          policy.ConfirmationNone,
		},
		policy.RequestProposal{
			Planning:     policy.PlanningOptional,
			Mutation:     true,
			Risk:         policy.RiskExternalEffect,
			Evidence:     policy.EvidenceVerification,
			Confirmation: policy.ConfirmationAlways,
		},
	)

	if resolved.Planning != policy.PlanningRecommended || resolved.MutationAuthorization != policy.MutationDenied {
		t.Fatalf("proposal relaxed host policy: %+v", resolved)
	}
	if !resolved.MutationIntent || resolved.Risk != policy.RiskExternalEffect || resolved.Evidence != policy.EvidenceVerification || resolved.Confirmation != policy.ConfirmationAlways {
		t.Fatalf("proposal caution was lost: %+v", resolved)
	}
}

func TestResolveToolOnlyNarrowsManifest(t *testing.T) {
	manifest := tools.ExclusiveManifest(tools.EffectFile, tools.ToolKinds.FILESYSTEM, tools.ToolKinds.MUTATION)
	request := policy.RequestPolicy{MutationAuthorization: policy.MutationDenied}
	resolved := policy.ResolveTool(manifest, request, policy.ToolNarrowing{})
	if resolved.Allowed || resolved.Manifest.Direct || resolved.Manifest.Nested || resolved.Manifest.Call || resolved.Manifest.Batch {
		t.Fatal("denied mutation retained execution exposure")
	}
	if resolved.Manifest.Effect != tools.EffectFile {
		t.Fatal("resolution erased manifest classification")
	}

	read := tools.ReadManifest(tools.ToolKinds.FILESYSTEM)
	resolved = policy.ResolveTool(read, policy.RequestPolicy{}, policy.ToolNarrowing{
		ExcludeKinds: []tools.ToolKind{tools.ToolKinds.NETWORK},
	})
	if !resolved.Manifest.Call || !resolved.Manifest.Nested {
		t.Fatal("unrelated narrowing removed read capability")
	}
}

func TestToolNarrowingCannotRestoreManifestCapability(t *testing.T) {
	manifest := tools.DirectManifest(tools.ToolKinds.FILESYSTEM)
	if (policy.ToolNarrowing{RequireUses: []tools.ToolUsage{tools.ToolUsages.NESTED}}).Allows(manifest) {
		t.Fatal("narrowing granted nested execution absent from manifest")
	}
	if (policy.ToolNarrowing{RequireKinds: []tools.ToolKind{tools.ToolKinds.NETWORK}}).Allows(manifest) {
		t.Fatal("narrowing granted a missing kind")
	}
}

func TestToolNarrowingCloneOwnsSlices(t *testing.T) {
	original := policy.ToolNarrowing{ExcludeKinds: []tools.ToolKind{tools.ToolKinds.NETWORK}}
	clone := original.Clone()
	clone.ExcludeKinds[0] = tools.ToolKinds.REMOTE
	if original.ExcludeKinds[0] != tools.ToolKinds.NETWORK {
		t.Fatal("narrowing clone aliases exclusion kinds")
	}
}

type proposalInterpreter struct {
	proposal policy.RequestProposal
	text     string
}

func (i *proposalInterpreter) Propose(_ context.Context, text string) (policy.RequestProposal, error) {
	i.text = text
	return i.proposal, nil
}

func TestResolveRequestTextUsesUntrustedProposalWithHostDefaults(t *testing.T) {
	interpreter := &proposalInterpreter{proposal: policy.RequestProposal{
		Mutation:     true,
		Risk:         policy.RiskExternalEffect,
		Confirmation: policy.ConfirmationAlways,
	}}
	resolved, err := policy.ResolveRequestText(t.Context(), policy.RequestDefaults{
		Planning:              policy.PlanningRecommended,
		MutationAuthorization: policy.MutationDenied,
		Evidence:              policy.EvidenceResult,
	}, "please modify the workspace", interpreter)
	if err != nil {
		t.Fatal(err)
	}
	if interpreter.text != "please modify the workspace" {
		t.Fatalf("interpreter text = %q", interpreter.text)
	}
	if !resolved.MutationIntent || resolved.MutationAuthorization != policy.MutationDenied || resolved.Risk != policy.RiskExternalEffect || resolved.Confirmation != policy.ConfirmationAlways {
		t.Fatalf("resolved proposal = %+v", resolved)
	}
}

func TestResolveRequestTextWithoutInterpreterUsesDefaults(t *testing.T) {
	resolved, err := policy.ResolveRequestText(t.Context(), policy.RequestDefaults{
		Planning:              policy.PlanningRequired,
		MutationAuthorization: policy.MutationConfirm,
		Evidence:              policy.EvidenceVerification,
	}, "raw request is not parsed here", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Planning != policy.PlanningRequired || resolved.MutationIntent || resolved.MutationAuthorization != policy.MutationConfirm || resolved.Evidence != policy.EvidenceVerification {
		t.Fatalf("default resolution = %+v", resolved)
	}
}

func TestResolveToolForUseEnforcesRequestedUseAndDefinitionEffects(t *testing.T) {
	manifest := tools.ReadManifest(tools.ToolKinds.FILESYSTEM)
	spec := tools.ToolSpec{Mutates: true}
	resolved := policy.ResolveToolForUse(manifest, spec, policy.RequestPolicy{
		MutationAuthorization: policy.MutationAllowed,
		Confirmation:          policy.ConfirmationForMutation,
	}, policy.ToolNarrowing{}, tools.ToolUsages.DIRECT)
	if resolved.Allowed {
		t.Fatal("direct execution bypassed a manifest without direct exposure")
	}
	resolved = policy.ResolveToolForUse(tools.ExclusiveManifest(tools.EffectFile, tools.ToolKinds.MUTATION), tools.ToolSpec{}, policy.RequestPolicy{
		MutationAuthorization: policy.MutationAllowed,
		Confirmation:          policy.ConfirmationForMutation,
	}, policy.ToolNarrowing{}, tools.ToolUsages.DIRECT)
	if !resolved.Allowed || !resolved.RequiresConfirmation {
		t.Fatalf("mutation confirmation was not enforced: %+v", resolved)
	}
}

func TestResolveToolForUseTreatsWorkspaceAccessAsMutation(t *testing.T) {
	access := tools.WorkspaceAccesses.WRITE
	resolved := policy.ResolveToolForUse(tools.DirectManifest(tools.ToolKinds.INSPECTION), tools.ToolSpec{WorkspaceAccess: access}, policy.RequestPolicy{
		MutationAuthorization: policy.MutationAllowed,
		Confirmation:          policy.ConfirmationForMutation,
	}, policy.ToolNarrowing{}, tools.ToolUsages.DIRECT)
	if !resolved.RequiresConfirmation {
		t.Fatal("workspace write did not require confirmation")
	}
}

func TestResolveToolConfirmationAlwaysCoversReadsAndMutations(t *testing.T) {
	read := tools.ReadManifest(tools.ToolKinds.FILESYSTEM)
	mutation := tools.ExclusiveManifest(tools.EffectFile, tools.ToolKinds.MUTATION)
	for _, tc := range []struct {
		name     string
		manifest tools.ToolManifest
		want     bool
	}{
		{name: "read", manifest: read, want: true},
		{name: "mutation", manifest: mutation, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := policy.ResolveTool(tc.manifest, policy.RequestPolicy{MutationAuthorization: policy.MutationAllowed, Confirmation: policy.ConfirmationAlways}, policy.ToolNarrowing{})
			if got.RequiresConfirmation != tc.want {
				t.Fatalf("RequiresConfirmation = %t, want %t", got.RequiresConfirmation, tc.want)
			}
		})
	}
	denied := policy.ResolveTool(mutation, policy.RequestPolicy{MutationAuthorization: policy.MutationDenied, Confirmation: policy.ConfirmationAlways}, policy.ToolNarrowing{})
	if denied.Allowed || denied.RequiresConfirmation {
		t.Fatalf("denial did not win: %+v", denied)
	}
}

func TestResolveToolClassifiesMutationDefinitions(t *testing.T) {
	manifest := tools.DirectManifest(tools.ToolKinds.INSPECTION)
	for _, spec := range []tools.ToolSpec{{Mutates: true}, {WorkspaceAccess: tools.WorkspaceAccesses.WRITE}} {
		got := policy.ResolveToolForUse(manifest, spec, policy.RequestPolicy{MutationAuthorization: policy.MutationConfirm}, policy.ToolNarrowing{}, tools.ToolUsages.DIRECT)
		if !got.RequiresConfirmation {
			t.Fatalf("mutation definition did not require confirmation: %+v", got)
		}
	}
}
