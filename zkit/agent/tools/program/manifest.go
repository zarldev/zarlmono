package program

import (
	"context"
	"fmt"
	"slices"

	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/options"
)

// Features is the host's immutable turn policy, not a grant from a script.
type Features struct {
	Filter         tools.KindFilter
	ForegroundBash bool
	AnchorEdit     bool
	FileCreate     bool
	ResultGet      bool
}

// Capability is one resolved, host-local declaration. It carries no handler.
type Capability struct{ tools.ToolManifest }

// Manifest freezes the membership of the trusted registry for this turn.
// Remote and late registrations are direct-only, even on a familiar name.
type Manifest struct{ local map[tools.ToolName]Capability }

// NewManifest binds declarations to the local registry before composition.
func NewManifest(ctx context.Context, local *tools.Registry, features Features) Manifest {
	m := Manifest{local: make(map[tools.ToolName]Capability)}
	for tool := range local.Tools(ctx) {
		spec := tool.Definition()
		m.local[spec.Name] = features.Classify(spec)
	}
	return m
}

// Classify narrows a local tool's declaration with the host feature ceiling.
func (f Features) Classify(spec tools.ToolSpec) Capability {
	c := Capability{spec.Manifest}
	c.Kinds = slices.Clone(c.Kinds)
	if !c.Nested || len(c.Kinds) == 0 || !c.Matches(f.Filter) || c.Matches(blockedKinds) {
		return direct(spec)
	}
	switch c.Effect {
	case tools.EffectProcess:
		if !f.ForegroundBash || spec.Name != code.ToolNameBash || !c.Has(tools.ToolKinds.SHELL) {
			return direct(spec)
		}
	case tools.EffectFile:
		edit := f.AnchorEdit && spec.Name == code.ToolNameEdit && c.Has(tools.ToolKinds.ANCHORED)
		create := f.FileCreate && spec.Name == code.ToolNameWrite && c.Has(tools.ToolKinds.FILESYSTEM) && c.Has(tools.ToolKinds.MUTATION)
		if !edit && !create {
			return direct(spec)
		}
	case "":
		if !c.Has(tools.ToolKinds.INSPECTION) || c.Has(tools.ToolKinds.MUTATION) || (c.Has(tools.ToolKinds.RECOVERY) && !f.ResultGet) {
			return direct(spec)
		}
	default:
		return direct(spec)
	}
	return c.restrict(spec)
}

var blockedKinds = tools.KindFilter{Any: []tools.ToolKind{tools.ToolKinds.REMOTE, tools.ToolKinds.DYNAMIC, tools.ToolKinds.INTERPRETER, tools.ToolKinds.ORCHESTRATION, tools.ToolKinds.DELEGATION, tools.ToolKinds.COMPUTER}}

// Resolve rechecks the current definition against its registration ceiling.
func (m Manifest) Resolve(spec tools.ToolSpec) Capability {
	c, ok := m.local[spec.Name]
	if !ok || !c.Nested || !spec.Manifest.Nested || !slices.Equal(c.Kinds, spec.Manifest.Kinds) || c.Effect != spec.Manifest.Effect {
		return direct(spec)
	}
	c.Kinds = slices.Clone(c.Kinds)
	c.Direct = c.Direct && spec.Manifest.Direct
	c.Call = c.Call && spec.Manifest.Call
	c.Batch = c.Batch && spec.Manifest.Batch
	c.RootOnly = c.RootOnly || spec.Manifest.RootOnly
	c.Serial = c.Serial || spec.Manifest.Serial
	return c.restrict(spec)
}

func direct(spec tools.ToolSpec) Capability {
	return Capability{spec.DirectOnly()}
}

func (c Capability) restrict(spec tools.ToolSpec) Capability {
	switch c.Effect {
	case tools.EffectProcess:
		if !spec.AffectsWorkspace || spec.Mutates || spec.Access() != tools.WorkspaceAccesses.WRITE {
			return direct(spec)
		}
	case tools.EffectFile:
		if !spec.Mutates || spec.Access() != tools.WorkspaceAccesses.WRITE {
			return direct(spec)
		}
	default:
		if spec.ChangesWorkspace() || spec.Access() == tools.WorkspaceAccesses.WRITE || spec.DispatchBarrier {
			return direct(spec)
		}
	}
	c.Serial = c.Serial || c.Effect != ""
	c.Batch = c.Batch && !c.Serial
	if !c.Call && !c.Batch {
		return direct(spec)
	}
	return c
}

func (c Capability) admit(ctx context.Context, nc nestedCall) *tools.Error {
	if !c.Allows(tools.ToolUsages.NESTED) || (!nc.Batch && !c.Allows(tools.ToolUsages.SINGLE)) {
		return tools.Permission(op, fmt.Sprintf("tool %q is not allowed from program", nc.Name))
	}
	if nc.Batch && !c.Allows(tools.ToolUsages.BATCH) {
		if c.Serial {
			return tools.Permission(op, fmt.Sprintf("%q cannot run in call_many; use call(%q, args) and check ok before continuing", nc.Name, nc.Name))
		}
		return tools.Permission(op, fmt.Sprintf("tool %q is not allowed in call_many", nc.Name))
	}
	if c.RootOnly && (taskscope.DepthFrom(ctx) != 0 || taskscope.WorkModeFrom(ctx).IsValid()) {
		return tools.Permission(op, fmt.Sprintf("nested %s is unavailable to delegated tasks", nc.Name))
	}
	if c.Effect == tools.EffectProcess {
		return code.CheckForegroundBash(nc.Args)
	}
	return nil
}

func (m Manifest) acceptsEffects(name tools.ToolName, effects []tools.Effect) bool {
	c := m.local[name]
	for _, e := range effects {
		if !c.Call || c.Effect == "" || e.Kind != c.Effect {
			return false
		}
		if e.Kind == tools.EffectProcess && (e.Process == nil || e.Process.Background) {
			return false
		}
		if e.Kind == tools.EffectFile {
			want := tools.FileModify
			if name == code.ToolNameWrite {
				want = tools.FileCreate
			}
			if e.File == nil || e.File.Op != want {
				return false
			}
		}
	}
	return true
}

// WithManifest applies the host's registered tool policy to descriptions and dispatch.
func WithManifest(m Manifest) options.Option[Source] { return func(s *Source) { s.manifest = m } }

// ToolManifest reads the effective policy captured when the synthetic program
// tool was enumerated, including current visibility and task-scope restrictions.
// Other tools have no authority to publish nested capabilities.
func ToolManifest(tool tools.Tool) Manifest {
	if t, ok := tool.(programTool); ok {
		m := Manifest{local: make(map[tools.ToolName]Capability, len(t.allowed))}
		for _, spec := range t.allowed {
			m.local[spec.Name] = Capability{spec.Manifest}
		}
		return m
	}
	return Manifest{}
}

// Enabled reports whether a registered capability is active for single calls.
func (m Manifest) Enabled(name tools.ToolName) bool {
	return m.local[name].Allows(tools.ToolUsages.SINGLE)
}
