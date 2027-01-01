package engine

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/zarldev/zarlmono/zarlcode/catalog"
	"github.com/zarldev/zarlmono/zarlcode/home"
	"github.com/zarldev/zarlmono/zarlcode/prompts"
	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/agent/policy"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// measureSurface runs only on explicit inspection, after late registration.
// Local read tools can be hidden by program; remote and control definitions
// come from the final resolved roster, never from a second remote enumeration.
func (ins *Inspection) measureSurface(catalogue tools.Catalogue) {
	roster, err := json.Marshal(ins.Tools)
	if err != nil {
		ins.Errors = append(ins.Errors, "cannot measure tool roster")
		return
	}
	ins.RosterBytes = len(roster)
	mode := "build-v1"
	if ins.PlanMode {
		mode = "plan-v1"
	}
	ins.Surface, err = catalogue.Surface(mode, ins.Model)
	if err != nil {
		ins.Errors = append(ins.Errors, "cannot identify tool surface")
	}
}

// Inspection previews turn assembly using the latest published discovery
// snapshots: the resolved run target, tool roster, rendered system prompt,
// discovery errors, and loaded skills/agents/hooks. It starts no run and mutates
// no persistent state. The TUI maps it into its own presentation type.
type Inspection struct {
	PlanMode      bool
	Model         string
	WorkspaceRoot string
	SpawnDepth    int
	SpawnMaxIter  int
	Processes     []code.ProcessInfo
	Guardrails    guardrails.Deps
	MCPActive     bool
	Tools         []tools.ToolSpec
	// ToolMetadata is the owned trusted manifest snapshot used by diagnostics.
	ToolMetadata []tools.ToolSpec
	// InferenceMetadata is a bounded, redacted snapshot of recent auxiliary calls.
	// It contains no prompts, arguments, credentials, or host policy internals.
	InferenceMetadata []inference.InferenceMetadataSnapshot
	// RequestPolicy is the host-resolved request projection used for diagnostics;
	// it is not an execution grant and cannot widen the live tool gate.
	RequestPolicy policy.RequestPolicy
	// Surface also measures nested definitions omitted from the direct roster.
	// It describes exposure, not runtime authorization or cache freshness.
	Surface tools.Surface
	// RosterBytes is the JSON size of the direct ToolSpec list before provider conversion.
	RosterBytes             int
	PromptSystem            string
	PromptStack             prompts.Stack
	PromptSource            string
	PromptPreferencesSource string
	PromptResolutionMode    home.PromptResolutionMode
	Errors                  []string
	Skills                  []catalog.Skill
	Agents                  []catalog.Agent
	// Hooks is the discovered command-hook catalog — what the next turn's
	// hook guardrail will arm.
	Hooks []catalog.Hook
}

// Inspect builds an [Inspection] without reloading catalog or instruction
// files. Startup, turn assembly, and explicit catalog tools publish discovery
// snapshots; inspection uses those snapshots to avoid filesystem traversal in
// UI rendering. It still assembles the current guarded tool roster and prompt.
// An exclusive reservation or shutdown returns an unavailable diagnostic.
func (l *LiveRunner) Inspect(ctx context.Context) Inspection {
	var ins Inspection
	if l == nil {
		return ins
	}
	if !l.admission.enter() {
		ins.Errors = []string{l.admission.rejection().Error()}
		return ins
	}
	defer l.admission.leave()
	l.mu.Lock()
	ins.PlanMode = l.target.Plan || l.readOnly
	readOnly, unattended := l.readOnly, l.unattended
	provider := l.target.Provider
	webSearch := l.target.WebSearch
	ins.SpawnDepth = l.target.SpawnDepth
	ins.SpawnMaxIter = l.target.SpawnMaxIter
	ins.Model = l.target.Model
	profile := l.promptProfile
	pm := l.pm
	mcp := l.mcp
	l.mu.Unlock()

	ins.WorkspaceRoot = l.ws.Root()
	if pm != nil {
		ins.Processes = pm.List()
	}
	view := l.catalog.snapshot()
	ins.Errors = view.diagnostics()

	ins.Guardrails = l.guardrailDeps(ctx)
	defaults := requestDefaults(readOnly, ins.Guardrails.PlanFirst, unattended)
	admitted := policy.ResolveRequest(defaults, policy.RequestProposal{})
	ins.RequestPolicy = requestPolicyForMode(admitted, ins.PlanMode)
	ins.MCPActive = mcp != nil
	ins.Skills = slices.Clone(view.skills)
	ins.InferenceMetadata = l.inspectionInferenceMetadata()
	ins.Agents = slices.Clone(view.agents)
	ins.Hooks = slices.Clone(view.hooks)

	execution := turnExecution{request: ins.RequestPolicy, view: view, profiles: newProfileLimits(view)}
	execution.loop = coderunner.NewLoopGuard(l.ws, l.isPlan, false)
	src, reg, err := l.source(ctx, webSearch, execution, l.mcpExposure)
	if err != nil {
		ins.Errors = append(ins.Errors, "source: "+err.Error())
		return ins
	}

	// Turn assembly late-registers agent_spawn after runner.New because the tool
	// needs a parent runner. Mirror that with an inert client so the roster and
	// prompt match the next real turn without starting one.
	group := spawn.NewGroup()
	visible := newModeControlSource(NewModeFilteredSource(src, l.isPlan), &modeTransition{live: l, group: group})
	dummy := runner.New(inspectorClient{}, runner.WithTools(visible), runner.WithPrompt(runner.StaticPrompt("")), runner.WithSink(runner.NopSink{}))
	l.registerSpawnTools(ctx, reg, dummy, group, nil, ins.SpawnDepth, ins.SpawnMaxIter, execution)

	ins.ToolMetadata = tools.SnapshotToolSpecs(ctx, visible)
	catalogue, err := tools.ResolveCatalogue(ctx, visible)
	if err != nil {
		ins.Errors = append(ins.Errors, "cannot resolve tool catalogue")
		return ins
	}
	ins.Tools = catalogue.Direct
	ins.measureSurface(catalogue)
	selection := selectLivePrompt(ins.PlanMode, profile)
	ins.PromptSource = selection.BodySource
	ins.PromptPreferencesSource = selection.PreferencesSource
	ins.PromptResolutionMode = selection.ResolutionMode
	ins.Errors = append(ins.Errors, selection.Diagnostics...)
	roster := promptTools(catalogue)
	prompt, err := RenderLivePrompt(selection.Name, selection.Body, l.ws.Root(), ins.Skills, ins.Agents, view.docs, roster, selection.Preferences)
	if err != nil {
		ins.Errors = append(ins.Errors, "prompt: "+err.Error())
	} else {
		prompt = withRequestPolicyNotice(prompt, admitted, ins.PlanMode, roster)
		prompt = withDeliveryNotice(prompt, roster, completionDeliveryFor(provider).Automatic())
		ins.PromptSystem = prompt
		ins.PromptStack = buildPromptStackWithSources(selection.Name, selection.Body, prompt, promptStackSources{
			BodySource:            selection.BodySource,
			UserPreferences:       selection.Preferences,
			UserPreferencesSource: selection.PreferencesSource,
		}, ins.Skills, ins.Agents, view.docs)
	}
	return ins
}

// inspectorClient is an inert runner.Client: it never produces output, so the
// inspector can build a runner purely to enumerate the tool roster and render
// the prompt without making a model call.
type inspectorClient struct{}

func (inspectorClient) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	return func(func(llm.CompletionChunk, error) bool) {}
}
