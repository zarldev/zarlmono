package session

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	"github.com/zarldev/zarlmono/zarlcode/catalog"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

// DiscoverProfiles lists display-only agent and skill profiles for a workspace.
// Rows are sorted by displayed name, then kind, and labeled "Profile" rather
// than runtime evidence. Profiles can come from user or workspace catalogues;
// only declared settings are shown, never bodies or source paths. The
// second result counts catalogue diagnostics without exposing their contents.
// An empty root returns no profiles or diagnostics. IDs are display keys, not
// runtime identifiers or an indication that a profile is available to run.
func DiscoverProfiles(ctx context.Context, root string) ([]capability.Descriptor, int) {
	if root == "" {
		return nil, 0
	}
	agents, agentDiagnostics := catalog.LoadAgentsContext(ctx, root)
	skills, skillDiagnostics := catalog.LoadSkillsContext(ctx, root)
	diagnostics := len(agentDiagnostics) + len(skillDiagnostics)
	items := make(map[capability.ID]capability.Descriptor, len(agents)+len(skills))
	add := func(kind capability.Kind, name, description string, settings capability.AgentProfile) {
		// Don't turn a path-like name into a visible title or ID.
		if strings.ContainsAny(name, `/\`) {
			return
		}
		title := profileText(name, 96)
		if title == "" {
			return
		}
		id := capability.ID("profile." + string(kind) + "." + title)
		if _, exists := items[id]; exists {
			return // Distinct raw names may have the same redacted or clipped title.
		}
		items[id] = capability.Descriptor{
			ID:          id,
			Kind:        kind,
			Title:       title,
			Description: profileText(description, 512),
			Source:      "Profile",
			Agent:       settings,
		}
	}
	for _, agent := range agents {
		if ctx.Err() != nil {
			return nil, diagnostics
		}
		add(capability.KindAgent, agent.Name, agent.Description, agentSettings(agent))
	}
	for _, skill := range skills {
		if ctx.Err() != nil {
			return nil, diagnostics
		}
		add(capability.KindSkill, skill.Name, skill.Description, capability.AgentProfile{})
	}
	if ctx.Err() != nil {
		return nil, diagnostics
	}
	return slices.SortedFunc(maps.Values(items), func(a, b capability.Descriptor) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.Kind, b.Kind))
	}), diagnostics
}

// Catalogue rows are single-line, including descriptions with YAML block scalars.
var profileLineBreaks = strings.NewReplacer("\n", `\u000a`, "\t", `\u0009`, "\u2028", `\u2028`, "\u2029", `\u2029`)

func profileText(text string, limit int) string {
	text = transcript.RedactToolInputText(strings.TrimSpace(text))
	text = profileLineBreaks.Replace(transcript.EscapeToolInputControls(text))
	if len(text) <= limit {
		return text
	}
	const ellipsis = "…"
	end := limit - len(ellipsis)
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + ellipsis
}

func agentSettings(a catalog.Agent) capability.AgentProfile {
	return capability.AgentProfile{
		Provider:          profileText(a.Provider, 96),
		Model:             profileText(a.Model, 128),
		Mode:              a.Mode,
		MaxIterations:     a.MaxIterations,
		ThinkingRequested: a.Thinking,
		ToolOutputFormat:  profileText(a.ToolOutputFormat, 48),
		WorkspaceDeclared: a.Workspace != "",
	}
}

// ObservedCapabilities lists tools seen in this session, not an allowlist.
// Run names are historical labels, not evidence of installed profiles.
func (t *Thread) ObservedCapabilities() []capability.Descriptor {
	items := make(map[capability.ID]capability.Descriptor)
	for _, call := range t.calls {
		item := harnessDescriptor(capability.KindTool, call.Name, "Observed in this session. Availability depends on the current harness configuration.")
		items[item.ID] = item
	}
	return slices.SortedFunc(maps.Values(items), func(a, b capability.Descriptor) int { return strings.Compare(string(a.ID), string(b.ID)) })
}

// DescribeCapabilities projects an already resolved harness catalogue into owned
// desktop descriptors sorted by ID. It does no discovery or runner inspection.
// Exposure metadata describes where a tool was listed, not dispatch permission.
func DescribeCapabilities(roster tools.Catalogue, skills []catalog.Skill, agents []catalog.Agent) []capability.Descriptor {
	items := make(map[capability.ID]capability.Descriptor, len(roster.Direct)+len(roster.Nested)+len(skills)+len(agents))
	for _, spec := range roster.Nested {
		putToolDescriptor(items, spec, false)
	}
	for _, spec := range roster.Direct {
		putToolDescriptor(items, spec, true)
	}
	for _, skill := range skills {
		d := harnessDescriptor(capability.KindSkill, skill.Name, skill.Description)
		items[d.ID] = d
	}
	for _, agent := range agents {
		d := harnessDescriptor(capability.KindAgent, profileText(agent.Name, 96), profileText(agent.Description, 512))
		d.Agent = agentSettings(agent)
		items[d.ID] = d
	}
	return slices.SortedFunc(maps.Values(items), func(a, b capability.Descriptor) int {
		return strings.Compare(string(a.ID), string(b.ID))
	})
}

func putToolDescriptor(items map[capability.ID]capability.Descriptor, spec tools.ToolSpec, direct bool) {
	d := harnessDescriptor(capability.KindTool, spec.Name.String(), spec.Description)
	previous, exists := items[d.ID]
	if exists {
		d.Metadata = previous.Metadata
	} else {
		d.Metadata = make(map[string]string, 3)
	}
	if direct {
		d.Metadata["direct"] = "true"
	} else {
		if spec.Manifest.Call {
			d.Metadata["program_call"] = "true"
		}
		if spec.Manifest.Batch {
			d.Metadata["program_batch"] = "true"
		}
	}
	items[d.ID] = d
}

func harnessDescriptor(kind capability.Kind, name, description string) capability.Descriptor {
	return capability.Descriptor{
		ID:          capability.ID(string(kind) + "." + name),
		Kind:        kind,
		Title:       name,
		Description: description,
		Source:      "zarlcode",
	}
}
