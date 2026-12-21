package tools

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Exposure describes a host's roster and nested policy, never dispatch authority.
// Batch may be narrower than Call. A zero exposure publishes nothing.
type Exposure struct {
	Direct bool
	Call   bool
	Batch  bool
}

// SurfaceEntry measures a definition without retaining schema or description content.
type SurfaceEntry struct {
	Name             ToolName
	Exposure         Exposure
	SchemaBytes      int
	DescriptionBytes int
	Identity         [32]byte
}

// Surface inventories one resolved roster in canonical order. Identity excludes
// volatile tool prose. It is not a substitute for checking live permissions.
type Surface struct {
	Entries  []SurfaceEntry
	Identity [32]byte
}

// DescribeSurface takes already collision-resolved definitions. Both versions
// are host-owned: change them when authority or source semantics change.
func DescribeSurface(specs []ToolSpec, exposure func(ToolSpec) Exposure, authorityVersion, sourceVersion string) (Surface, error) {
	var surface Surface
	ordered := slices.Clone(specs)
	slices.SortFunc(ordered, func(a, b ToolSpec) int { return strings.Compare(a.Name.String(), b.Name.String()) })
	hash := sha256.New()
	for i, spec := range ordered {
		if i > 0 && ordered[i-1].Name == spec.Name {
			return Surface{}, fmt.Errorf("duplicate surface tool %q", spec.Name)
		}
		schema, err := json.Marshal(spec.Parameters)
		if err != nil {
			return Surface{}, fmt.Errorf("encode schema for %q: %w", spec.Name, err)
		}
		entry := SurfaceEntry{Name: spec.Name, Exposure: exposure(spec), SchemaBytes: len(schema), DescriptionBytes: len(spec.Description)}
		// ToolSpec.MarshalJSON intentionally omits host-only scope and barriers.
		scope := spec.WorkspaceScope
		encoded, err := json.Marshal([]any{"tool-surface-v1", authorityVersion, sourceVersion, spec.Name, json.RawMessage(schema), entry.Exposure, spec.Mutates, spec.AffectsWorkspace, spec.DispatchBarrier, spec.WorkspaceAccess.String(), scope.kind.String(), scope.argument, scope.fixed})
		if err != nil {
			return Surface{}, fmt.Errorf("encode tool identity for %q: %w", spec.Name, err)
		}
		entry.Identity = sha256.Sum256(encoded)
		hash.Write(entry.Identity[:])
		surface.Entries = append(surface.Entries, entry)
	}
	hash.Sum(surface.Identity[:0])
	return surface, nil
}
