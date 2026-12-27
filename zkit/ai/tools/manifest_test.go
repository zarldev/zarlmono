package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestManifestIdentityAndFilters(t *testing.T) {
	k, u := tools.ToolKinds, tools.ToolUsages
	spec := tools.ToolSpec{
		Name: "lookup",
		Manifest: func() tools.ToolManifest {
			m := tools.ReadManifest(k.SEARCH, k.FILESYSTEM)
			m.Guardrails.Ignore = []tools.GuardrailName{tools.GuardrailNameDecompose}
			return m
		}(),
	}
	describe := func(spec tools.ToolSpec) tools.Surface {
		t.Helper()
		s, err := tools.DescribeSurface([]tools.ToolSpec{spec}, func(s tools.ToolSpec) tools.Exposure { return s.Manifest.Exposure }, "v1", "local")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := describe(spec)
	for _, tc := range []struct {
		name   string
		filter tools.KindFilter
		want   int
	}{
		{"intersection", tools.KindFilter{All: []tools.ToolKind{k.INSPECTION, k.FILESYSTEM}, Any: []tools.ToolKind{k.NETWORK, k.SEARCH}, Uses: []tools.ToolUsage{u.SINGLE, u.BATCH}}, 1},
		{"exclusion wins", tools.KindFilter{Any: []tools.ToolKind{k.FILESYSTEM}, Exclude: []tools.ToolKind{k.SEARCH}}, 0},
		{"missing facet", tools.KindFilter{All: []tools.ToolKind{k.NETWORK, k.SEARCH}}, 0},
		{"wrong usage", tools.KindFilter{Uses: []tools.ToolUsage{u.SINGLE, u.DIRECT}}, 0},
		{"no replay", tools.KindFilter{Uses: []tools.ToolUsage{u.REPLAY}}, 0},
		{"no automatic reuse", tools.KindFilter{Uses: []tools.ToolUsage{u.REUSE}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(base.Filter(tc.filter)); got != tc.want {
				t.Fatalf("entries=%d want %d", got, tc.want)
			}
		})
	}
	before, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.Manifest = tools.ReadManifest(k.FILESYSTEM, k.SEARCH, k.SEARCH)
	spec.Manifest.Guardrails.Ignore = []tools.GuardrailName{tools.GuardrailNameDecompose}
	spec.Manifest.Example = "new wording"
	if describe(spec).Identity != base.Identity {
		t.Fatal("order or prose changed authority identity")
	}
	spec.Manifest.RootOnly = true
	if describe(spec).Identity == base.Identity {
		t.Fatal("root-only policy did not change identity")
	}
	after, err := json.Marshal(spec)
	if err != nil || string(before) != string(after) {
		t.Fatal("host policy altered provider tool JSON")
	}
	filtered := base.Filter(tools.KindFilter{})
	filtered[0].Manifest.Kinds[0] = k.REMOTE
	if base.Entries[0].Manifest.Has(k.REMOTE) {
		t.Fatal("filtered view aliased inventory")
	}
	surface := describe(spec)
	filtered = surface.Filter(tools.KindFilter{})
	filtered[0].Manifest.Guardrails.Ignore[0] = tools.GuardrailName("other")
	if surface.Entries[0].Manifest.Guardrails.Ignore[0] != tools.GuardrailNameDecompose {
		t.Fatal("filtered guardrail policy aliased surface inventory")
	}
}
func TestDirectOnlyOwnsManifestMetadata(t *testing.T) {
	manifest := tools.ReadManifest(tools.ToolKinds.SEARCH)
	manifest.Guardrails.Ignore = []tools.GuardrailName{tools.GuardrailNameDecompose}
	spec := tools.ToolSpec{Name: "lookup", Manifest: manifest}

	direct := spec.DirectOnly()
	direct.Guardrails.Ignore[0] = tools.GuardrailName("other")
	if spec.Manifest.Guardrails.Ignore[0] != tools.GuardrailNameDecompose {
		t.Fatal("direct-only manifest aliased guardrail policy")
	}
}

func TestSnapshotToolSpecsOwnsManifestMetadata(t *testing.T) {
	manifest := tools.ReadManifest(tools.ToolKinds.SEARCH)
	manifest.Guardrails.Ignore = []tools.GuardrailName{tools.GuardrailNameDecompose}
	tool := snapshotTool{spec: tools.ToolSpec{Name: "lookup", Manifest: manifest}}
	registry := tools.NewRegistry(tool)

	snapshot := tools.SnapshotToolSpecs(t.Context(), registry)
	if len(snapshot) != 1 {
		t.Fatalf("snapshot length = %d, want 1", len(snapshot))
	}
	snapshot[0].Manifest.Guardrails.Ignore[0] = tools.GuardrailName("other")
	if tool.spec.Manifest.Guardrails.Ignore[0] != tools.GuardrailNameDecompose {
		t.Fatal("snapshot aliased tool manifest metadata")
	}
}

type snapshotTool struct {
	spec tools.ToolSpec
}

func (t snapshotTool) Definition() tools.ToolSpec { return t.spec }

func (snapshotTool) Execute(context.Context, tools.ToolCall) (*tools.ToolResult, error) {
	return nil, errors.New("snapshot tool fixture")
}
