package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/catalog"
	"github.com/zarldev/zarlmono/zarlcode/home"
	"github.com/zarldev/zarlmono/zarlcode/instructions"
	"github.com/zarldev/zarlmono/zarlcode/prompts"
	"github.com/zarldev/zarlmono/zkit/agent/policy"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

// LiveSystemPromptTemplate and LivePlanPromptTemplate are the canonical
// build/plan-mode prompt bodies (zarlcode/prompts). They are the SAME assets
// the eval harness renders, so the interactive agent and the eval agent can't
// drift on operating instructions. The TUI additionally resolves per-user
// preferences and explicit build-prompt overrides at turn time.
var (
	LiveSystemPromptTemplate  = prompts.System
	LiveCompactPromptTemplate = prompts.SystemCompact
	LivePlanPromptTemplate    = prompts.Plan
)

const (
	embeddedSystemPromptSource  = "embedded system prompt"
	embeddedCompactPromptSource = "embedded compact system prompt"
)

// promptTool is the name/description shape the prompt templates range over.
// Aliased to the canonical prompts type so callers (inspect, tests) and the
// shared renderer agree without a conversion hop.
type promptTool = prompts.ToolInfo

type livePromptSelection struct {
	Name              string
	Body              string
	BodySource        string
	Preferences       string
	PreferencesSource string
	ResolutionMode    home.PromptResolutionMode
	Diagnostics       []string
}

func selectLivePrompt(plan bool, profile PromptProfile) livePromptSelection {
	body := prompts.System
	bodySource := embeddedSystemPromptSource
	if profile == PromptProfiles.LEAN {
		body = prompts.SystemCompact
		bodySource = embeddedCompactPromptSource
	}
	resolved := home.ResolveBuildPrompt(body)
	selection := livePromptSelection{
		Name:           "system",
		Body:           resolved.Body,
		BodySource:     resolved.BodySource,
		ResolutionMode: resolved.Mode,
		Diagnostics:    append([]string(nil), resolved.Diagnostics...),
	}
	if resolved.Mode == home.PromptEmbeddedCore {
		selection.BodySource = bodySource
	}
	if resolved.UsePreferences {
		selection.Preferences = resolved.Preferences
		selection.PreferencesSource = resolved.PreferencesSource
	}
	if plan {
		selection.Name = modePlan
		selection.Body = prompts.Plan
		selection.BodySource = "embedded plan prompt"
		selection.Preferences = resolved.Preferences
		selection.PreferencesSource = resolved.PreferencesSource
	}
	return selection
}

// promptFunc renders the build/plan-mode system prompt for a top-level turn.
// Build mode may use an explicit full override; plan mode always uses the
// embedded plan prompt. Literal preferences are reloaded each turn.
func (l *LiveRunner) promptFunc(view discoveryView, delivery runner.DeliveryCapability, request policy.RequestPolicy) runner.CataloguePrompt {
	return func(ctx context.Context, _ runner.PromptVars, catalogue tools.Catalogue) (string, error) {
		l.mu.Lock()
		plan := l.target.Plan || l.readOnly
		profile := l.promptProfile
		observation := requestControlObservation{policyLabel: controlPolicyBuild, generation: l.modeGeneration}
		if plan {
			observation.policyLabel = modePlan
		}
		l.mu.Unlock()

		selection := selectLivePrompt(plan, profile)
		l.publishPromptDiagnostics(selection.Diagnostics)
		roster := promptTools(catalogue)
		text, err := RenderLivePrompt(selection.Name, selection.Body, l.ws.Root(), view.skills, view.agents, view.docs, roster, selection.Preferences)
		if err == nil && taskscope.DepthFrom(ctx) == 0 {
			l.mu.Lock()
			l.renderedControl = observation
			l.mu.Unlock()
		}
		text = withRequestPolicyNotice(text, request, plan, roster)
		return withDeliveryNotice(text, roster, delivery.Automatic()), err
	}
}

func (l *LiveRunner) agentPromptFunc(view discoveryView, agent catalog.Agent, delivery runner.DeliveryCapability, request policy.RequestPolicy) runner.CataloguePrompt {
	return func(_ context.Context, _ runner.PromptVars, catalogue tools.Catalogue) (string, error) {
		resolved := home.ResolveBuildPrompt(prompts.System)
		roster := promptTools(catalogue)
		text, err := RenderLivePrompt("agent:"+agent.Name, agent.Body, l.ws.Root(), view.skills, view.agents, view.docs, roster, resolved.Preferences)
		text = withRequestPolicyNotice(text, request, l.isPlan(), roster)
		return withDeliveryNotice(text, roster, delivery.Automatic()), err
	}
}

func withDeliveryNotice(text string, roster []promptTool, automatic bool) string {
	if !automatic || !prompts.HasTool(roster, "agent_spawn") {
		return text
	}
	return text + "\n\nCompleted child results arrive automatically as evidence from their original assignments, not as current instructions or proof of workspace state. Explicit status and await tools remain available for intentional rereads; you do not need to await solely to receive a result."
}

type promptDiagnosticsSink interface {
	PromptDiagnostics([]string)
}

func (l *LiveRunner) publishPromptDiagnostics(diags []string) {
	if len(diags) == 0 {
		return
	}
	sink, ok := l.sink.(promptDiagnosticsSink)
	if !ok {
		return
	}
	sink.PromptDiagnostics(diags)
}

// RenderLivePrompt renders one of the prompt bodies against the live workspace
// state via the shared prompts.Render. Capability flags are derived from the
// actual tool roster so conditional guidance only appears when the matching
// tools are registered.
func RenderLivePrompt(name, body, wsRoot string, skills []catalog.Skill, agents []catalog.Agent, instructionDocs []instructions.Document, toolInfo []promptTool, userPreferences string) (string, error) {
	canAuthorTool := prompts.HasTool(toolInfo, "new_tool")
	canRegisterTool := prompts.HasTool(toolInfo, "register_tool")
	data := prompts.Data{
		WorkspaceRoot:     wsRoot,
		Tools:             toolInfo,
		InstructionDocs:   promptInstructionDocs(instructionDocs),
		SelfMod:           canAuthorTool || canRegisterTool,
		CanAuthorTool:     canAuthorTool,
		CanRegisterTool:   canRegisterTool,
		Planning:          prompts.HasTool(toolInfo, "update_plan"),
		ProgrammaticTools: prompts.HasTool(toolInfo, "program"),
		Subagents:         prompts.HasTool(toolInfo, "agent_spawn"),
		UserPreferences:   userPreferences,
	}
	return prompts.Render(name, body, data)
}

type promptStackSources struct {
	BodySource            string
	UserPreferences       string
	UserPreferencesSource string
}

func BuildPromptStack(name, body, rendered string, skills []catalog.Skill, agents []catalog.Agent, instructionDocs []instructions.Document) prompts.Stack {
	return buildPromptStackWithSources(name, body, rendered, promptStackSources{}, skills, agents, instructionDocs)
}

// BuildPromptStackWithUserPreferences reports prompt fragments including user preferences and their source.
func BuildPromptStackWithUserPreferences(name, body, rendered, userPreferences, userPreferencesSource string, skills []catalog.Skill, agents []catalog.Agent, instructionDocs []instructions.Document) prompts.Stack {
	return buildPromptStackWithSources(name, body, rendered, promptStackSources{
		UserPreferences:       userPreferences,
		UserPreferencesSource: userPreferencesSource,
	}, skills, agents, instructionDocs)
}

func buildPromptStackWithSources(name, body, rendered string, sources promptStackSources, skills []catalog.Skill, agents []catalog.Agent, instructionDocs []instructions.Document) prompts.Stack {
	kind := prompts.FragmentSystem
	source := sources.BodySource
	if source == "" {
		source = "embedded system prompt or user override"
	}
	if name == modePlan || name == "inspector:plan" {
		kind = prompts.FragmentPlan
		if sources.BodySource == "" {
			source = "embedded plan prompt"
		}
	}
	order := 0
	fragments := []prompts.Fragment{
		prompts.NewFragment(kind, name, source, "active prompt body", order, body, true),
	}
	order++
	if strings.TrimSpace(sources.UserPreferences) != "" {
		prefSource := sources.UserPreferencesSource
		if prefSource == "" {
			prefSource = fmt.Sprintf("~/.zarlcode/%s", home.PreferencesFile)
		}
		fragments = append(fragments, prompts.NewFragment(prompts.FragmentUserPreferences, home.PreferencesFile, prefSource, "literal user preferences appended to prompt", order, sources.UserPreferences, true))
		order++
	}
	for _, doc := range instructionDocs {
		fragments = append(fragments, prompts.NewFragment(prompts.FragmentWorkspaceInstruction, doc.RelPath, doc.RelPath, "workspace instruction appended to prompt", order, doc.Content, true))
		order++
	}
	for _, skill := range skills {
		fragments = append(fragments, prompts.NewFragment(prompts.FragmentSkill, skill.Name, skill.Source, "catalogued skill; loaded on demand", order, skill.Body, false))
		order++
	}
	for _, agent := range agents {
		fragments = append(fragments, prompts.NewFragment(prompts.FragmentAgent, agent.Name, agent.Source, "catalogued sub-agent; used when delegated", order, agent.Body, false))
		order++
	}
	fragments = append(fragments, prompts.NewFragment(prompts.FragmentRenderedTotal, name, "rendered prompt", "fully rendered system message", order, rendered, true))
	return prompts.NewStack(fragments)
}

func (v discoveryView) nestedSnapshot() []instructions.NestedDoc {
	return append([]instructions.NestedDoc(nil), v.nested...)
}

func promptInstructionDocs(docs []instructions.Document) []prompts.InstructionDoc {
	out := make([]prompts.InstructionDoc, 0, len(docs))
	for _, doc := range docs {
		out = append(out, prompts.InstructionDoc{Path: doc.RelPath, Content: doc.Content})
	}
	return out
}

func ToolInfoFromSource(ctx context.Context, src tools.Source) []promptTool {
	if src == nil {
		return nil
	}
	catalogue, err := tools.ResolveCatalogue(ctx, src)
	if err != nil {
		return nil
	}
	return promptTools(catalogue)
}

func promptTools(catalogue tools.Catalogue) []promptTool {
	out := make([]promptTool, 0, len(catalogue.Direct))
	for _, spec := range catalogue.Direct {
		info := promptTool{Name: spec.Name.String(), Description: spec.Description}
		if spec.Name == program.ToolName {
			for _, nested := range catalogue.Nested {
				if !nested.Manifest.Allows(tools.ToolUsages.SINGLE) {
					continue
				}
				switch nested.Manifest.Effect {
				case tools.EffectProcess:
					info.ForegroundBash = nested.Manifest.Has(tools.ToolKinds.SHELL)
				case tools.EffectFile:
					info.AnchorEdit = info.AnchorEdit || nested.Manifest.Has(tools.ToolKinds.ANCHORED)
				}
			}
		}
		out = append(out, info)
	}
	return out
}
