package tools

import (
	"context"
	"fmt"
	"slices"
)

// Catalogue is the read-only view for one request. Direct definitions retain
// provider order. Nested definitions are the interpreter's effective grants,
// not every declaration from the underlying registry. Schemas are borrowed.
type Catalogue struct {
	Direct []ToolSpec
	Nested []ToolSpec
}

type toolGateKey struct{}

// WithToolGate attaches the host's gate for direct and interpreted tool calls.
// Delegation must intersect this with any inherited restrictions.
func WithToolGate(ctx context.Context, gate func(ToolSpec) bool) context.Context {
	return context.WithValue(ctx, toolGateKey{}, gate)
}

// ToolGateFrom returns the live dispatch restriction, or nil for an ungated task.
func ToolGateFrom(ctx context.Context) func(ToolSpec) bool {
	gate, _ := ctx.Value(toolGateKey{}).(func(ToolSpec) bool)
	return gate
}

// ResolveCatalogue enumerates the source once after registration. The task gate
// narrows advertised tools, never grants dispatch authority. Only a visible
// local interpreter can describe the tools behind it.
func ResolveCatalogue(ctx context.Context, source Iterable) (Catalogue, error) {
	gate := ToolGateFrom(ctx)
	var c Catalogue
	seen := make(map[ToolName]struct{})
	for tool := range source.Tools(ctx) {
		spec := tool.Definition()
		if gate != nil && !gate(spec) || ValidateToolSpec(spec) != nil {
			continue
		}
		if _, exists := seen[spec.Name]; exists {
			return Catalogue{}, fmt.Errorf("duplicate tool name %q", spec.Name)
		}
		seen[spec.Name] = struct{}{}
		if spec.Manifest.Has(ToolKinds.INTERPRETER) {
			if interpreter, ok := tool.(interface{ NestedDefinitions() []ToolSpec }); ok {
				c.Nested = append(c.Nested, interpreter.NestedDefinitions()...)
			}
		}
		// Direct-only is the effective default, including when the host has
		// disabled the interpreter. Merge actual grants below, not raw intent.
		spec.Manifest = spec.DirectOnly()
		c.Direct = append(c.Direct, spec)
	}
	for _, nested := range c.Nested {
		if !nested.Manifest.Direct {
			continue
		}
		for i := range c.Direct {
			if c.Direct[i].Name == nested.Name {
				c.Direct[i].Manifest = nested.Manifest
				break
			}
		}
	}
	return c, nil
}

// DirectOnly preserves classification and coordination while withdrawing all
// nested exposure. The returned manifest owns its kinds.
func (s ToolSpec) DirectOnly() ToolManifest {
	m := s.Manifest
	m.Kinds = slices.Clone(m.Kinds)
	m.Exposure = Exposure{Direct: true}
	m.Nested = false
	m.Serial = m.Serial || s.DispatchBarrier || s.Access() == WorkspaceAccesses.WRITE
	return m
}

// Surface measures each effective definition once, including hidden reads.
func (c Catalogue) Surface(authorityVersion, sourceVersion string) (Surface, error) {
	all := slices.Clone(c.Direct)
	for _, spec := range c.Nested {
		if !spec.Manifest.Direct {
			all = append(all, spec)
		}
	}
	return DescribeSurface(all, func(spec ToolSpec) Exposure { return spec.Manifest.Exposure }, authorityVersion, sourceVersion)
}
