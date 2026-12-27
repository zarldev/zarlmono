package coderunner_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/agent/sourcechain"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

type readAccess struct {
	revoked bool
	checks  int
}

func (*readAccess) Name() string { return "fixture_read_access" }
func (g *readAccess) Before(_ context.Context, c tools.ToolCall) error {
	if c.ToolName == "read" {
		g.checks++
		if g.revoked {
			return tools.Permission("read", "fixture denied")
		}
	}
	return nil
}

type fixturePath struct {
	Path string `json:"path"`
}

func trackedFixture(t *testing.T, access *readAccess, value *string, partial bool) tools.Source {
	t.Helper()
	reg := tools.NewRegistry()
	params := tools.SchemaFor[fixturePath]()
	if err := reg.Register(tools.New(tools.ToolSpec{Name: "read", Manifest: tools.ReadManifest(tools.ToolKinds.FILESYSTEM), Parameters: params}, func(context.Context, fixturePath) (string, error) { return *value, nil })); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(tools.New(tools.ToolSpec{Name: "edit", Parameters: params, Mutates: true}, func(context.Context, fixturePath) (string, error) {
		*value = "changed"
		if partial {
			return "", errors.New("partial write")
		}
		return "written", nil
	})); err != nil {
		t.Fatal(err)
	}
	src, _, err := coderunner.GuardedSource(reg, guardrails.Deps{WorkspaceRoot: t.TempDir(), ReadBeforeWriteMode: guardrails.ReadBeforeWriteStrict, Extra: []guardrails.Guardrail{access}}, sourcechain.Pipeline{})
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func fixtureCall(t *testing.T, ctx context.Context, src tools.Source, name tools.ToolName) *tools.ToolResult {
	t.Helper()
	args := tools.ToolParameters{"path": "file.txt"}
	if name == program.ToolName {
		args = tools.ToolParameters{"script": `emit(call("read",{"path":"file.txt"}))`}
	}
	result, err := src.Execute(ctx, tools.ToolCall{ID: "fixture", ToolName: name, Arguments: args})
	if err != nil || result == nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

func TestGuardedReadFreshness(t *testing.T) {
	for _, nested := range []bool{false, true} {
		for _, tc := range []struct{ name, want string }{
			{"repeat", "original"}, {"external write", "changed"}, {"partial write", "changed"}, {"other task write", "changed"}, {"revoked", "fixture denied"},
		} {
			t.Run(fmt.Sprintf("nested=%t/%s", nested, tc.name), func(t *testing.T) {
				value := "original"
				gate := &readAccess{}
				src := trackedFixture(t, gate, &value, tc.name == "partial write")
				ctx := taskscope.WithID(t.Context(), "parent")
				reader, name := src, tools.ToolName("read")
				if nested {
					p, err := program.NewSource(src, program.WithExposure(coderunner.ProgramExposure))
					if err != nil {
						t.Fatal(err)
					}
					reader, name = p, program.ToolName
				}
				first := fixtureCall(t, ctx, reader, name)
				if !first.Success || !strings.Contains(fmt.Sprint(first.Data), "original") {
					t.Fatalf("first read: %+v", first)
				}
				switch tc.name {
				case "revoked":
					gate.revoked = true
				case "external write":
					value = "changed"
				case "other task write":
					other := taskscope.WithID(t.Context(), "other")
					if !fixtureCall(t, other, src, "read").Success || !fixtureCall(t, other, src, "edit").Success {
						t.Fatal("other task could not write")
					}
				case "partial write":
					if fixtureCall(t, ctx, src, "edit").Success || value != "changed" {
						t.Fatal("expected a failed edit with a partial effect")
					}
				}
				before := gate.checks
				next := fixtureCall(t, ctx, reader, name)
				text := fmt.Sprint(next.Data) + next.Error
				if gate.checks != before+1 || !strings.Contains(text, tc.want) || tc.want != "original" && strings.Contains(text, "original") {
					t.Fatalf("checks=%d result=%+v", gate.checks, next)
				}
			})
		}
	}
}

func TestGuardedReadLoopAndEvidenceLifetime(t *testing.T) {
	value := "first"
	gate := &readAccess{}
	src := trackedFixture(t, gate, &value, false)
	ctx := taskscope.WithID(t.Context(), "task")
	if fixtureCall(t, ctx, src, "edit").Success {
		t.Fatal("edit without evidence")
	}
	for range 2 {
		if !fixtureCall(t, ctx, src, "read").Success {
			t.Fatal("unexpected early read rejection")
		}
	}
	if third := fixtureCall(t, ctx, src, "read"); third.Success || !strings.Contains(third.Error, "duplicate call") {
		t.Fatalf("missing loop check: %+v", third)
	}
	value = "different"
	if next := fixtureCall(t, ctx, src, "read"); !next.Success || next.Data != value {
		t.Fatal("changed result hidden by loop check")
	}
	if !fixtureCall(t, ctx, src, "edit").Success {
		t.Fatal("read evidence lost")
	}
	src.(interface{ ForgetTask(taskscope.ID) }).ForgetTask("task")
	if fixtureCall(t, ctx, src, "edit").Success {
		t.Fatal("evidence survived task cleanup")
	}
}

func TestManifestReadTracking(t *testing.T) {
	k := tools.ToolKinds
	for _, tc := range []struct {
		name     tools.ToolName
		manifest tools.ToolManifest
		track    bool
	}{
		{"file_map", tools.ReadManifest(k.FILESYSTEM, k.SEARCH), true},
		{"retrieve_code", tools.ReadManifest(k.FILESYSTEM, k.SEARCH), true},
		{"new_listing", tools.ReadManifest(k.CATALOGUE), true},
		{"network", tools.ReadManifest(k.NETWORK, k.SEARCH), false},
		{"receipt", tools.ReceiptManifest(false), false},
		{"read", tools.DirectManifest(k.REMOTE, k.FILESYSTEM, k.INSPECTION), false},
	} {
		t.Run(tc.name.String(), func(t *testing.T) {
			calls := 0
			reg := tools.NewRegistry(tools.New(tools.ToolSpec{Name: tc.name, Manifest: tc.manifest}, func(context.Context, fixturePath) (string, error) {
				calls++
				return "same", nil
			}))
			src, _, err := coderunner.GuardedSource(reg, guardrails.Deps{WorkspaceRoot: t.TempDir()}, sourcechain.Pipeline{})
			if err != nil {
				t.Fatal(err)
			}
			ctx := taskscope.WithID(t.Context(), "read-task")
			for i := 1; i <= 3; i++ {
				got := fixtureCall(t, ctx, src, tc.name)
				if calls != i || got.Success != (i < 3 || !tc.track) {
					t.Fatalf("iteration %d: handler calls=%d result=%+v", i, calls, got)
				}
			}
		})
	}
}
