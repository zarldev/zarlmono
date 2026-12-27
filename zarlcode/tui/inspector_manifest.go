package tui

import (
	"fmt"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

var manifestFilters = []struct {
	name   string
	filter tools.KindFilter
}{
	{"all", tools.KindFilter{}},
	{"direct advertised", tools.KindFilter{Uses: []tools.ToolUsage{tools.ToolUsages.DIRECT}}},
	{"nested eligible", tools.KindFilter{Uses: []tools.ToolUsage{tools.ToolUsages.NESTED}}},
	{"batch reads", tools.KindFilter{All: []tools.ToolKind{tools.ToolKinds.INSPECTION}, Uses: []tools.ToolUsage{tools.ToolUsages.BATCH}}},
	{"serial calls", tools.KindFilter{Uses: []tools.ToolUsage{tools.ToolUsages.SINGLE, tools.ToolUsages.SERIAL}}},
	{"workspace reads", tools.KindFilter{All: []tools.ToolKind{tools.ToolKinds.FILESYSTEM, tools.ToolKinds.INSPECTION}, Exclude: []tools.ToolKind{tools.ToolKinds.MUTATION}}},
	{"shell / process", tools.KindFilter{Any: []tools.ToolKind{tools.ToolKinds.SHELL, tools.ToolKinds.PROCESS}}},
	{"mutations", tools.KindFilter{All: []tools.ToolKind{tools.ToolKinds.MUTATION}}},
	{"network / remote", tools.KindFilter{Any: []tools.ToolKind{tools.ToolKinds.NETWORK, tools.ToolKinds.REMOTE}}},
	{"history", tools.KindFilter{Uses: []tools.ToolUsage{tools.ToolUsages.HISTORY}}},
}

func (d *inspector) manifestLines(width int) []string {
	s := d.snapshot.Manifest
	filter := manifestFilters[d.manifestFilter]
	entries := s.Filter(filter.filter)
	lines := []string{headerLine(fmt.Sprintf("manifest · %s · %d/%d", filter.name, len(entries), len(s.Entries)), width, palette.Primary.On),
		"  m roster · f next filter · PgUp/PgDn scroll",
		fmt.Sprintf("  policy: %x · preview roster JSON: %d B (before provider conversion)", s.Identity[:6], d.snapshot.RosterBytes),
		"  Eligibility is not permission. Guards still apply; Plan blocks are shown separately.",
		"  Historical lookup does not grant execution, reuse, or replay.", ""}
	for _, entry := range entries {
		m := entry.Manifest
		var kinds []string
		for _, kind := range m.Kinds {
			kinds = append(kinds, kind.String())
		}
		if len(kinds) == 0 {
			kinds = append(kinds, "unclassified")
		}
		lines = append(lines, fmt.Sprintf("  %s · %s", palette.Info.On(entry.Name.String()), surfaceEntryLabels(entry, d.snapshot.PlanMode)), fmt.Sprintf("    %s · workspace %s · schema JSON %d B · description %d B", strings.Join(kinds, " + "), entry.Access, entry.SchemaBytes, entry.DescriptionBytes))
	}
	return lines
}

// surfaceEntryLabels describes resolved exposure, not authority to execute.
func surfaceEntryLabels(entry tools.SurfaceEntry, plan bool) string {
	m := entry.Manifest
	var labels []string
	if entry.Exposure.Direct {
		labels = append(labels, "direct advertised")
	} else {
		labels = append(labels, "not direct")
	}
	if m.Allows(tools.ToolUsages.NESTED) {
		labels = append(labels, "nested eligible")
	} else {
		labels = append(labels, "not nested")
	}
	if m.Allows(tools.ToolUsages.SINGLE) {
		labels = append(labels, "single call")
	}
	switch {
	case m.Allows(tools.ToolUsages.BATCH):
		labels = append(labels, "batch eligible")
	case m.Effect == tools.EffectProcess && m.Allows(tools.ToolUsages.SINGLE):
		labels = append(labels, "ordered call_many")
	case m.Nested:
		labels = append(labels, "no batch")
	}
	if m.Allows(tools.ToolUsages.SERIAL) {
		labels = append(labels, "serial")
	}
	if m.RootOnly && m.Allows(tools.ToolUsages.HISTORY) {
		labels = append(labels, "root only")
	} else if m.RootOnly && m.Nested {
		labels = append(labels, "nested root only")
	}
	if m.Allows(tools.ToolUsages.HISTORY) {
		labels = append(labels, "historical lookup")
		if !m.RootOnly {
			labels = append(labels, "not root-restricted")
		}
	}
	if plan && !engine.PlanAllows(entry.Name) {
		labels = append(labels, "Plan blocked")
	}
	return strings.Join(labels, ", ")
}
