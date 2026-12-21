package tools_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestSurfaceIdentity(t *testing.T) {
	a := tools.ToolSpec{Name: "read", Description: "one", Parameters: tools.SchemaFor[struct {
		Path string `json:"path"`
	}]()}
	b := tools.ToolSpec{Name: "list"}
	describe := func(a, b tools.ToolSpec, authority, source string, batch bool) tools.Surface {
		t.Helper()
		surface, err := tools.DescribeSurface([]tools.ToolSpec{a, b}, func(tools.ToolSpec) tools.Exposure { return tools.Exposure{Call: true, Batch: batch} }, authority, source)
		if err != nil {
			t.Fatal(err)
		}
		return surface
	}
	baseline := describe(a, b, "plan", "1", true)
	a.Description = "different prose"
	reordered := describe(b, a, "plan", "1", true)
	if baseline.Identity != reordered.Identity || reordered.Entries[0].Name != "list" || reordered.Entries[1].DescriptionBytes != len(a.Description) || reordered.Entries[1].SchemaBytes == 0 {
		t.Fatalf("unstable or unmeasured surface: %+v", reordered)
	}
	barrier, scoped, changed := a, a, a
	barrier.DispatchBarrier = true
	scoped.WorkspaceScope = tools.WorkspaceScopeArgument("path")
	changed.Parameters = b.Parameters
	for _, tc := range []struct {
		name              string
		spec              tools.ToolSpec
		authority, source string
		batch             bool
	}{
		{"authority", a, "build", "1", true}, {"source", a, "plan", "2", true}, {"scope", scoped, "plan", "1", true}, {"schema", changed, "plan", "1", true}, {"policy", a, "plan", "1", false}, {"barrier", barrier, "plan", "1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if describe(b, tc.spec, tc.authority, tc.source, tc.batch).Identity == baseline.Identity {
				t.Fatal("identity unchanged")
			}
		})
	}
}
