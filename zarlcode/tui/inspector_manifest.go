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
	{"direct", tools.KindFilter{Uses: []tools.ToolUsage{tools.ToolUsages.DIRECT}}},
	{"nested", tools.KindFilter{Uses: []tools.ToolUsage{tools.ToolUsages.NESTED}}},
	{"parallel reads", tools.KindFilter{All: []tools.ToolKind{tools.ToolKinds.INSPECTION}, Uses: []tools.ToolUsage{tools.ToolUsages.BATCH}}},
	{"sequential calls", tools.KindFilter{Uses: []tools.ToolUsage{tools.ToolUsages.SINGLE, tools.ToolUsages.SERIAL}}},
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
		fmt.Sprintf("  policy: %x · direct roster: %d B", s.Identity[:6], d.snapshot.RosterBytes),
		"  Eligibility only. Guards still apply. No automatic result reuse or replay.", ""}
	for _, entry := range entries {
		m := entry.Manifest
		var kinds, uses []string
		for _, kind := range m.Kinds {
			kinds = append(kinds, kind.String())
		}
		if len(kinds) == 0 {
			kinds = append(kinds, "unclassified")
		}
		for _, use := range []tools.ToolUsage{tools.ToolUsages.DIRECT, tools.ToolUsages.NESTED, tools.ToolUsages.SINGLE, tools.ToolUsages.BATCH, tools.ToolUsages.SERIAL, tools.ToolUsages.HISTORY} {
			if m.Allows(use) {
				uses = append(uses, use.String())
			}
		}
		if m.RootOnly && m.Nested {
			uses = append(uses, "root only")
		}
		if d.snapshot.PlanMode && !engine.PlanAllows(entry.Name) {
			uses = append(uses, "blocked in Plan")
		}
		lines = append(lines, fmt.Sprintf("  %s · %s", palette.Info.On(entry.Name.String()), strings.Join(uses, ", ")), fmt.Sprintf("    %s · workspace %s · schema %d B · description %d B", strings.Join(kinds, " + "), entry.Access, entry.SchemaBytes, entry.DescriptionBytes))
	}
	return lines
}
