package tools

import (
	"context"
	"slices"
	"strings"
)

// ToolManifest is a local tool's upper bound on program use. The zero value
// is direct-only. No provider or remote JSON can supply this declaration.
type ToolManifest struct {
	Kinds []ToolKind
	Exposure
	Nested   bool
	Serial   bool
	RootOnly bool
	Effect   EffectKind
	// Guardrails declares tool-specific guardrail participation. It is host
	// policy, not model authority; remote descriptions cannot supply it.
	Guardrails GuardrailPolicy
	Cache      CachePolicy
	// Signature narrows the nested argument surface (for example, no background).
	Signature string
	// Example is model guidance, not part of semantic result identity.
	Example string `json:"-"`
}

// CachePolicy records historical lookup separately from automatic reuse.
// Neither historical access nor a matching fingerprint grants execution.
type CachePolicy struct {
	HistoricalOnly bool
	AllowReuse     bool
	AllowReplay    bool
}

// GuardrailPolicy describes typed tool-specific guardrail participation.
type GuardrailPolicy struct {
	Ignore []GuardrailName
}

// Ignores reports whether this policy excludes a named guardrail.
func (p GuardrailPolicy) Ignores(name GuardrailName) bool {
	return name != "" && slices.Contains(p.Ignore, name)
}

// Clone returns an owned copy of manifest metadata.
func (m ToolManifest) Clone() ToolManifest {
	m.Kinds = slices.Clone(m.Kinds)
	m.Guardrails.Ignore = slices.Clone(m.Guardrails.Ignore)
	return m
}

// SnapshotToolSpecs resolves the current tool definitions into an owned snapshot.
// The caller controls the source trust boundary; this function does not promote
// remote descriptions into host policy.
func SnapshotToolSpecs(ctx context.Context, source Iterable) []ToolSpec {
	var specs []ToolSpec
	for tool := range source.Tools(ctx) {
		spec := tool.Definition()
		spec.Manifest = spec.Manifest.Clone()
		specs = append(specs, spec)
	}
	return specs
}

// KindFilter combines required, alternative and excluded facets. Empty
// criteria are unconstrained; exclusions always win.
type KindFilter struct {
	All, Any, Exclude []ToolKind
	// Uses requires every listed execution or retention use.
	Uses []ToolUsage
}

// Allows evaluates one use independently of tool kind or live authorization.
func (m ToolManifest) Allows(use ToolUsage) bool {
	switch use {
	case ToolUsages.DIRECT:
		return m.Direct
	case ToolUsages.NESTED:
		return m.Nested
	case ToolUsages.SINGLE:
		return m.Nested && m.Call
	case ToolUsages.BATCH:
		return m.Nested && m.Batch && !m.Serial
	case ToolUsages.SERIAL:
		return m.Serial
	case ToolUsages.HISTORY:
		return m.Cache.HistoricalOnly
	case ToolUsages.REUSE:
		return m.Cache.AllowReuse
	case ToolUsages.REPLAY:
		return m.Cache.AllowReplay
	default:
		return false
	}
}

// Has reports whether the manifest declares a specific valid facet.
func (m ToolManifest) Has(kind ToolKind) bool {
	return kind.IsValid() && slices.Contains(m.Kinds, kind)
}

// TracksRead selects local observations for duplicate detection after fresh
// execution. It is neither permission to read nor permission to reuse a result.
func (m ToolManifest) TracksRead() bool {
	return m.Effect == "" && m.Matches(KindFilter{
		All:     []ToolKind{ToolKinds.INSPECTION},
		Any:     []ToolKind{ToolKinds.FILESYSTEM, ToolKinds.CATALOGUE},
		Exclude: []ToolKind{ToolKinds.MUTATION, ToolKinds.NETWORK, ToolKinds.REMOTE, ToolKinds.DYNAMIC, ToolKinds.RECOVERY, ToolKinds.HISTORICAL},
	})
}

// Matches applies every nonempty criterion to the same tool.
func (m ToolManifest) Matches(f KindFilter) bool {
	for _, use := range f.Uses {
		if !m.Allows(use) {
			return false
		}
	}
	for _, kind := range f.Exclude {
		if m.Has(kind) {
			return false
		}
	}
	for _, kind := range f.All {
		if !m.Has(kind) {
			return false
		}
	}
	for _, kind := range f.Any {
		if m.Has(kind) {
			return true
		}
	}
	return len(f.Any) == 0
}

// DirectManifest declares a tool that stays outside nested execution.
func DirectManifest(kinds ...ToolKind) ToolManifest {
	names := slices.Clone(kinds)
	slices.SortFunc(names, func(a, b ToolKind) int { return strings.Compare(a.String(), b.String()) })
	return ToolManifest{Kinds: slices.Compact(names), Exposure: Exposure{Direct: true}}
}

// ReadManifest moves the read behind program when enabled. Batch is a
// separate declaration; no call is satisfied by a memoized answer.
func ReadManifest(kinds ...ToolKind) ToolManifest {
	m := DirectManifest(append(slices.Clone(kinds), ToolKinds.INSPECTION)...)
	m.Exposure = Exposure{Call: true, Batch: true}
	m.Nested = true
	return m
}

// ExclusiveManifest requires an explicit host grant and never allows a batch.
func ExclusiveManifest(effect EffectKind, kinds ...ToolKind) ToolManifest {
	m := DirectManifest(kinds...)
	m.Effect = effect
	m.Nested = true
	m.Call = true
	m.Serial = true
	m.RootOnly = true
	return m
}

// ReceiptManifest declares a historical reader. Reading never reruns a tool.
func ReceiptManifest(nested bool) ToolManifest {
	m := DirectManifest(ToolKinds.RECOVERY, ToolKinds.HISTORICAL, ToolKinds.INSPECTION)
	// Direct output receipts are conversation-scoped; durable reads are root-only.
	m.RootOnly = nested
	m.Cache.HistoricalOnly = true
	m.Nested = nested
	m.Call = nested
	return m
}

// Filter returns matching measured entries in stable surface order.
func (s Surface) Filter(f KindFilter) []SurfaceEntry {
	var out []SurfaceEntry
	for _, entry := range s.Entries {
		if entry.Manifest.Matches(f) {
			entry.Manifest.Kinds = slices.Clone(entry.Manifest.Kinds)
			entry.Manifest.Guardrails.Ignore = slices.Clone(entry.Manifest.Guardrails.Ignore)
			out = append(out, entry)
		}
	}
	return out
}
