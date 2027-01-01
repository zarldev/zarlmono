package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/hooks"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	agentcompact "github.com/zarldev/zarlmono/zkit/agent/compact"
	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/agent/policy"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
	"github.com/zarldev/zarlmono/zkit/agent/sourcechain"
	"github.com/zarldev/zarlmono/zkit/agent/swarm"
	boardtools "github.com/zarldev/zarlmono/zkit/agent/tools/board"
	programtools "github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	computertools "github.com/zarldev/zarlmono/zkit/ai/tools/computer"
	"github.com/zarldev/zarlmono/zkit/ai/tools/dynamic"
	"github.com/zarldev/zarlmono/zkit/ai/tools/fetch"
	"github.com/zarldev/zarlmono/zkit/options"
)

// guardrailDeps is the single source of the production guardrail configuration:
// the verifiers, fan-out caps, and test-edit policy. source() wires these into
// the chain and the inspector reports them from the same place, so a change
// here can't drift from what the inspector shows.
// Scoped inference remains disabled outside an opted-in swarm goal.
func (l *LiveRunner) guardrailDeps(ctx context.Context) guardrails.Deps {
	return l.guardrailDepsFor(ctx, false)
}

func (l *LiveRunner) guardrailDepsFor(ctx context.Context, headless bool) guardrails.Deps {
	return l.scopedGuardrailDeps(ctx, headless, inference.Scope{}, nil)
}

func (l *LiveRunner) scopedGuardrailDeps(ctx context.Context, headless bool, scope inference.Scope, auxiliary auxiliaryProviderFactory, observed ...*auxiliaryCollector) guardrails.Deps {
	var testEdit guardrails.Guardrail
	switch {
	case headless:
		// Headless stays strict for eval determinism, whatever the user set.
		testEdit = guardrails.NewTestEditStrict()
	case l.settings != nil:
		switch l.settings.TestEditMode(ctx) {
		case guardModeAdvisory:
			testEdit = guardrails.NewTestEditAdvisory()
		case guardModeStrict:
			testEdit = guardrails.NewTestEditStrict()
		}
	}
	// Shared fan-out caps from coderunner so they can't drift from the eval;
	// StandardGuardrailDeps wires no language verifier by default. SkillLookup
	// is the TUI-only extra. DecomposeJudge arms the constrained-verdict judge
	// when the decompose_judge setting is on; nil keeps the deterministic path.
	deps := coderunner.StandardGuardrailDeps(l.ws.Root(), testEdit)
	deps.SkillLookup = l.catalog
	deps.DecomposeJudge = l.decomposeJudge(ctx, scope, auxiliary, observed...)
	deps.DecomposeIgnoredTools = append(deps.DecomposeIgnoredTools,
		spawn.ToolNameAgentSpawn,
		spawn.ToolNameAgentAwait,
		spawn.ToolNameAgentStatus,
		spawn.ToolNameAgentStop,
		spawn.ToolNameListAgentTasks,
	)
	// plan_first gate: refuse the first workspace-changing call until update_plan
	// has run. Off unless the user opts in (weak/local-model profile). PlanTool
	// matches what sourceWithDeps registers against the live plan store.
	if l.settings != nil && l.settings.PlanFirst(ctx) {
		deps.PlanFirst = true
		deps.PlanTool = code.ToolNameUpdatePlan
	}
	// fanout_fanoutCap > 0 overrides the per-tool exploration caps uniformly (bounds
	// context growth on small-window local models). 0 keeps the eval-shared
	// StandardFanoutLimits.
	if l.settings != nil {
		if fanoutCap := l.settings.FanoutCap(ctx); fanoutCap > 0 {
			deps.FanoutLimits = map[tools.ToolName]int{
				code.ToolNameLs:   fanoutCap,
				code.ToolNameGrep: fanoutCap,
				code.ToolNameGlob: fanoutCap,
			}
		}
		// Per-task agent_spawn budget, applied after the discovery-cap block
		// (which replaces the whole map and would otherwise drop it). 0 flows
		// through as "uncapped" since the guardrail treats a non-positive limit
		// as unbounded.
		if deps.FanoutLimits == nil {
			deps.FanoutLimits = map[tools.ToolName]int{}
		}
		deps.FanoutLimits[spawn.ToolNameAgentSpawn] = l.settings.SpawnFanoutCap(ctx)
		deps.ReadBeforeWriteMode = l.settings.ReadBeforeWriteMode(ctx)
		// Strict profile follows the sandbox: ON (the kernel is the real
		// boundary) keeps the static shell/read-before-write blocks; OFF is
		// the operator's opt-in to an unconfined, high-trust mode, so they
		// relax rather than provoke python-based evasion. Gated on the
		// setting (not whether Landlock materialised) so a sandbox that
		// failed to start stays strict. The ZARLCODE_SANDBOX env override
		// wins where set, matching the launch path.
		sandboxOn := l.settings.ShellSandbox(ctx)
		if enabled, ok := sandbox.EnvOverride(); ok {
			sandboxOn = enabled
		}
		deps.ShellLenient = l.settings.ShellGuardLenient(ctx, sandboxOn)
		// Always-on guardrails the user can drop from the chain. Names come
		// from the guardrails package so they can't drift from Name().
		if l.settings.ShellGuardOff(ctx) {
			// "off" removes the shell guardrail outright — a high-trust opt-in
			// beyond "lenient" (which keeps it and only relaxes the steers).
			// ShellLenient is then moot since the guardrail is gone.
			deps.Disabled = append(deps.Disabled, guardrails.NameShellPolicy)
		}
		if !l.settings.ImprovementGuard(ctx) {
			deps.Disabled = append(deps.Disabled, guardrails.NameImprovementLoop)
		}
		if !l.settings.SkillHints(ctx) {
			deps.Disabled = append(deps.Disabled, guardrails.NameSkillHint)
		}
	}
	return deps
}

// decomposeJudge resolves the optional constrained-verdict judge for the
// decompose guardrail. Resolved fresh per turn like the compactor, so
// toggling decompose_judge (or re-pointing judge_provider / judge_model)
// takes effect on the next turn without a restart. nil — judge off, no
// settings handle, or no provider to run it on — keeps the guardrail's
// deterministic advisory path.
func (l *LiveRunner) decomposeJudge(ctx context.Context, scope inference.Scope, auxiliary auxiliaryProviderFactory, observed ...*auxiliaryCollector) guardrails.VerdictJudge {
	settings := l.settings
	if settings == nil {
		return nil
	}
	judge := settings.decomposeJudgeTarget(ctx, l.RunTarget())
	if judge.provider == nil {
		return nil
	}
	opts := []guardrails.LLMVerdictJudgeOption{guardrails.WithVerdictInferenceScope(scope, judge.model)}
	if len(observed) != 0 && observed[0] != nil {
		opts = append(opts, guardrails.WithVerdictObservationSink(func(ctx context.Context, o guardrails.VerdictObservation) {
			observed[0].observe(ctx, AuxiliaryObservation{Kind: AuxiliaryKinds.JUDGE, Inference: o.Inference, ResponseValid: o.Valid})
		}))
	}
	return guardrails.NewLLMVerdictJudge(auxiliary.bind(AuxiliaryAccountingPurposes.PURPOSEJUDGE, judge), opts...)
}

// source registers the standard tools and arms the production guardrail
// chain + diff recorder over them. Falls back to the bare registry if the
// chain can't be built. Built fresh per run so guardrail state (decompose
// counters, improvement loop) resets per turn.
//
// It returns the wrapped source AND the underlying registry: the caller
// late-registers the spawn tool onto the registry after building the runner
// (the registry enumerates lazily, so it's visible to the turn's schema).
func (l *LiveRunner) source(ctx context.Context, webSearch tools.Tool, execution turnExecution, exposure *dynamic.MCPExposure) (tools.Source, *tools.Registry, error) {
	deps := l.scopedGuardrailDeps(ctx, execution.headless, execution.scope, execution.bound.auxiliary, execution.auxiliary)
	// The admitted request owns planning requirements for the whole turn.
	deps.PlanFirst = execution.request.Planning == policy.PlanningRequired
	deps.PlanTool = code.ToolNameUpdatePlan
	reg := tools.NewRegistry()
	l.mu.Lock()
	toolEnv := cloneStringMap(l.toolEnv)
	programOutputs := l.programOutputs
	l.mu.Unlock()

	// Optional tool clusters, gated by settings so a lean local-model setup can
	// shrink the surface. Resolved per turn (toggling re-shapes the next turn's
	// roster). Background off → bash registers foreground-only and the
	// bash_output/stop_process/list_processes trio is omitted (pm = nil).
	enableWeb, enableMCP, enableBackground, enableProgrammatic := true, true, true, true
	enableComputer, enableOutputRecovery := true, false
	foregroundBash := l.programForegroundBash
	anchorEdit := false
	programParallel := 0
	if l.settings != nil {
		sctx := ctx
		enableWeb = l.settings.EnableWeb(sctx)
		enableMCP = l.settings.EnableMCP(sctx)
		enableBackground = l.settings.EnableBackground(sctx)
		enableProgrammatic = l.settings.ProgrammaticTools(sctx)
		enableComputer = l.settings.EnableComputer(sctx)
		enableOutputRecovery = l.settings.ProgramOutputRecovery(sctx)
		foregroundBash = foregroundBash || l.settings.ProgramForegroundBash(sctx)
		anchorEdit = l.settings.ProgramEdit(sctx)
		programParallel = l.settings.ProgrammaticParallelCalls(sctx)
	}
	pmArg := l.pm
	if !enableBackground {
		pmArg = nil
	}
	coderunner.RegisterStandardTools(reg, l.ws, pmArg,

		coderunner.WithToolSandbox(l.sandbox),
		coderunner.WithToolEnv(toolEnv),
	)

	if generator, ok := l.RunTarget().Provider.(llm.ImageGenerator); ok {
		_ = reg.Register(NewImageGenerationTool(l.ws, generator))
	}

	durable := enableProgrammatic && l.programResults != nil && l.toolOutputSink != nil && !execution.headless
	if durable {
		if err := reg.Register(NewResultGetTool(l.toolOutputSink.Store, l.resultScope)); err != nil {
			return nil, nil, fmt.Errorf("register result reader: %w", err)
		}
	}
	if enableProgrammatic && enableOutputRecovery {
		_ = reg.Register(programtools.NewOutputReadTool(programOutputs))
	}

	// update_plan isn't in the standard set (it needs a UI-hooked PlanStore);
	// register it here bound to the live store so the agent's structured plan
	// flows to the plan overlay. Registered before GuardedSource so it runs
	// under the same guardrail chain as every other tool.
	if l.planStore != nil {
		_ = reg.Register(code.NewUpdatePlanTool(l.planStore))
	}

	// web_search isn't part of the standard code tool set (it needs an
	// external search backend), so register it here when one is configured.
	// Registered before GuardedSource so it runs under the same guardrail
	// chain as every other tool.
	if enableWeb && webSearch != nil {
		_ = reg.Register(webSearch)
	}

	if enableComputer && l.computer != nil {
		computertools.Register(reg, l.computer, l.computer)
	}

	// web_fetch — HTTP GET fast path, chromedp fallback for JS-heavy pages.
	// Gated with web_search under the enable_web cluster toggle.
	if enableWeb {
		ft := l.fetchTool
		if ft == nil {
			ft = fetch.New()
		}
		if l.settings != nil {
			ft.ConfigureChromeBinary(l.settings.ChromeBinPath(ctx))
		}
		_ = reg.Register(ft)
	}

	if l.catalog != nil {
		// Skill/agent catalogue tools are active lookup surfaces. The catalogues are
		// intentionally NOT inlined into prompts; local models should not pay that
		// token cost unless the user asks for a skill/sub-agent or the task clearly
		// needs one.
		_ = reg.Register(NewListSkillsTool(l.catalog))
		_ = reg.Register(NewCreateSkillTool(l.catalog))
		_ = reg.Register(NewLoadSkillTool(l.catalog))
		_ = reg.Register(&listAgentsTool{catalog: l.catalog, limits: execution.profiles})
	}

	// Nested instruction docs (non-root AGENTS.md / CLAUDE.md) are discoverable
	// via list_instructions and loadable via instruction_load, mirroring the
	// skill/agent lazy-loading surface. Registered before GuardedSource so
	// they run under the same guardrail chain.
	_ = reg.Register(NewListInstructionsTool(execution.view.nestedSnapshot))
	_ = reg.Register(NewLoadInstructionTool(l.ws.Root(), execution.view.nestedSnapshot))

	// MCP: the connect/disconnect/list tools mutate the persistent registry
	// (so connections survive across turns), and every tool already exposed by
	// a connected server is merged onto this turn's registry. Registered before
	// GuardedSource so MCP tool calls run under the same guardrail chain. Gated
	// by the enable_mcp cluster toggle.
	if l.mcp != nil && enableMCP {
		_ = reg.Register(dynamic.NewMCPConnect(l.mcp))
		_ = reg.Register(dynamic.NewMCPDisconnect(l.mcp))
		_ = reg.Register(dynamic.NewMCPList(l.mcp))
	}

	// Diff recorder: capture write/edit mutations and stream
	// them to the timeline (ordered with tool events via the sink pump).
	var pipeline sourcechain.Pipeline
	if l.sink != nil {
		pipeline = sourcechain.NewPipeline(
			sourcechain.WithDiffRecorder(func(src tools.Source) tools.Source {
				return diffrecorder.NewWithEventSink(src, l.ws.Root(), diffrecorder.NewClassifier(), l.sink.DiffEvent)
			}),
		)
	}
	deferred := prefs.DefaultMCPToolExposure == "deferred"
	if enableMCP && l.settings != nil {
		var err error
		deferred, err = l.settings.DeferredMCP(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	requestPolicy := func() policy.RequestPolicy { return requestPolicyForMode(execution.request, l.isPlan()) }
	base := tools.Source(NewApprovedPolicyToolSource(reg, requestPolicy, l.approval))
	if enableMCP && deferred && exposure != nil {
		reserved := append([]tools.ToolName(nil), semanticHostToolNames()...)
		for tool := range reg.Tools(ctx) {
			reserved = append(reserved, tool.Definition().Name)
		}
		exposure.Reserve(reserved...)
		for _, tool := range exposure.ControlTools() {
			if err := reg.Register(tool); err != nil {
				return nil, nil, fmt.Errorf("register MCP selection tool: %w", err)
			}
		}
		remote := NewApprovedPolicyToolSource(newReservedRemoteSource(exposure.Source()), requestPolicy, l.approval)
		base = &mcpSelectionScope{Source: ComposeSources(base, remote)}
	} else if enableMCP && l.mcpHost != nil {
		base = ComposeSources(base, NewApprovedPolicyToolSource(newReservedRemoteSource(l.mcpHost), requestPolicy, l.approval))
	}
	base = newGuidanceSource(base, execution.view.nestedSnapshot())
	// User-defined command hooks ride the same chain as the production
	// guardrails, appended last so they only see calls the production set
	// already admitted. Compiled fresh per turn from the catalog snapshot, so
	// editing a hook file takes effect on the next turn like skills do.
	// Tool-specific retry policy comes from the trusted local manifest. Remote
	// descriptions cannot opt themselves out of guardrail accounting.
	for _, spec := range tools.SnapshotToolSpecs(ctx, reg) {
		if spec.Manifest.Guardrails.Ignores(guardrails.NameDecompose) {
			deps.DecomposeIgnoredTools = append(deps.DecomposeIgnoredTools, spec.Name)
		}
	}

	if hg, err := hooks.NewGuardrail(l.ws.Root(), execution.view.hooks); err != nil {
		return nil, nil, fmt.Errorf("compile hooks: %w", err)
	} else if !hg.Empty() {
		deps.Extra = append(deps.Extra, hg)
	}

	guarded, _, err := coderunner.GuardedSource(base, deps, pipeline)
	if err != nil {
		return nil, nil, fmt.Errorf("guarded tool source: %w", err)
	}
	// Check workflow admission before any inner pre/post hooks, just as for
	// direct calls. The outer guard cannot authorize an inner operation.
	guarded = newRequestPolicySource(guarded, requestPolicy)
	guarded = NewModeFilteredSource(guarded, l.isPlan)
	if enableProgrammatic {
		programLimits := programtools.Limits{}
		if programParallel > 0 {
			programLimits.MaxParallelCalls = programParallel
			if programParallel > 20 {
				programLimits.MaxToolCalls = programParallel
			}
		}
		root := !execution.headless && !execution.delegated
		manifest := programtools.NewManifest(ctx, reg, programtools.Features{ForegroundBash: root && foregroundBash, AnchorEdit: root && anchorEdit, ResultGet: root && durable})
		programSource, err := programtools.NewSource(guarded,
			programtools.WithManifest(manifest),
			programtools.WithLimits(programLimits),
		)
		if err != nil {
			return nil, nil, fmt.Errorf("program tool source: %w", err)
		}
		if enableOutputRecovery {
			programtools.WithOutputRetainer(programOutputs)(programSource)
		}
		// Program is synthetic and was added after the ordinary source was
		// guarded. Guard only its outer boundary with a fresh chain; direct tools
		// keep using the original chain, while nested program calls re-enter it.
		// The synthetic wrapper reserves exclusive access when shell is enabled,
		// but only the inner chain sees update_plan and the actual bash command.
		// Enforce plan-first there, not against an unrelated empty plan ledger.
		boundaryDeps := deps
		boundaryDeps.PlanFirst = false
		programBoundary, err := sourcechain.New(programSource, boundaryDeps)
		if err != nil {
			return nil, nil, fmt.Errorf("program boundary guardrails: %w", err)
		}
		approvedProgramBoundary := newApprovalBoundarySource(programBoundary.Source, requestPolicy, l.approval, programtools.ToolName)
		guarded = RouteToolBoundary(programSource, approvedProgramBoundary, programtools.ToolName)
	}
	return guarded, reg, nil
}

type turnPolicy struct {
	target          RunTarget
	settings        *Settings
	thinking        bool
	compactEngine   string
	compactTarget   auxiliaryTarget
	maxIterations   int
	reserve         int
	temperature     float32
	streamIdle      time.Duration
	modelOptions    llm.ModelOptions
	autoCompact     bool
	spawnConcurrent int
	spawnRuntime    time.Duration
}

func (l *LiveRunner) resolveTurnPolicy(ctx context.Context) turnPolicy {
	// Snapshot every re-pointable target field atomically. PLAN deliberately stays
	// live through l.isPlan so a mode change gates the next dispatch in this turn.
	l.mu.Lock()
	target := l.target.Clone()
	settings := l.settings
	thinking := l.thinkingEnabledForLocked(target)
	l.mu.Unlock()

	policy := turnPolicy{
		target:        target,
		settings:      settings,
		thinking:      thinking,
		compactEngine: agentcompact.EngineTiered,
		compactTarget: auxiliaryTargetFromRun(target),
		maxIterations: target.MaxIter,
		reserve:       target.Reserve,
		autoCompact:   true,
	}
	if policy.maxIterations <= 0 {
		policy.maxIterations = 20
	}
	if policy.reserve <= 0 {
		policy.reserve = liveReserveTokens
	}
	if settings == nil {
		return policy
	}

	policy.compactEngine = settings.CompactEngine(ctx)
	policy.compactTarget, _ = settings.resolveCompactor(ctx, policy.compactTarget)
	policy.temperature = settings.Temperature(ctx)
	policy.streamIdle = settings.ResponseTimeout(ctx)
	policy.autoCompact = settings.AutoCompact(ctx)
	policy.spawnConcurrent = settings.SpawnMaxConcurrent(ctx)
	policy.spawnRuntime = settings.SpawnMaxRuntime(ctx)
	if value := settings.TextVerbosity(ctx, target.Spec); value != "" {
		policy.modelOptions = llm.ModelOptions{"text_verbosity": value}
	}
	if value := settings.CodexEffort(ctx, target.Spec); value != "" {
		if policy.modelOptions == nil {
			policy.modelOptions = llm.ModelOptions{}
		}
		policy.modelOptions["reasoning_effort"] = value
	}
	if value := settings.ServiceTier(ctx, target.Spec); value != "" {
		if policy.modelOptions == nil {
			policy.modelOptions = llm.ModelOptions{}
		}
		policy.modelOptions["service_tier"] = value
	}
	return policy
}

// turn owns the root runner and every delegated task for one top-level run.
// Its close must finish before the LiveRunner marks that turn drained.
type turn struct {
	auxiliary       *auxiliaryCollector
	runner          *runner.Runner
	thinking        bool
	group           *spawn.Group
	coordinator     *tools.WorkspaceCoordinator
	ownsCoordinator bool
	inputs          *swarm.Inputs
}

func (t *turn) close(ctx context.Context) {
	if t.ownsCoordinator {
		t.coordinator.BeginShutdown()
	}
	// A cancelled run stops the children, but cannot abandon their join.
	// LiveRunner.Close bounds its caller's wait separately while keeping
	// shared dependencies alive until this owner has actually drained.
	_ = t.group.Close(context.WithoutCancel(ctx))
}

// Every runner in a turn inherits the same authority and accounting scope,
// but constructs fresh, stateful guardrails for its own tools.
type turnExecution struct {
	request   policy.RequestPolicy
	recording turnOptionsFactory
	bound     turnRecordingOptions
	headless  bool
	delegated bool
	scope     inference.Scope
	view      discoveryView
	profiles  profileLimits
	auxiliary *auxiliaryCollector
	evidence  *CompletionEvidence // shared only within this turn’s delegation tree
}

// Record effects before releasing the workspace lease. Otherwise another
// agent could edit a checked path between the check and its recording.
func (execution turnExecution) coordinatedSource(src tools.Source, coordinator *tools.WorkspaceCoordinator) tools.Source {
	if execution.evidence != nil {
		src = WithCompletionEvidence(src, execution.evidence)
	}
	return coderunner.CoordinateWorkspace(src, coordinator)
}

func (l *LiveRunner) buildTurn(ctx context.Context, spec runner.TaskSpec, execution turnExecution, collaboration *swarmTurn, extraOpts ...options.Option[runner.Runner]) (*turn, error) {
	request, err := l.resolveRequestPolicy(ctx, spec.Prompt)
	if err != nil {
		return nil, fmt.Errorf("resolve request policy: %w", err)
	}
	execution.request = request
	if collaboration != nil {
		execution.scope = collaboration.activation.InferenceScope()
	}
	scope := execution.scope
	if execution.auxiliary == nil {
		execution.auxiliary = &auxiliaryCollector{forward: l.forwardAuxiliaryObservation}
	}
	policy := l.resolveTurnPolicy(ctx)
	if execution.recording != nil {
		execution.bound = execution.recording(policy.target)
	}
	if collaboration != nil && !receivesAutomaticCompletion(policy.target.Provider) {
		return nil, ErrSwarmReceiver
	}
	view, err := l.catalog.refreshDiscovery(ctx, l.ws.Root())
	if err != nil {
		return nil, fmt.Errorf("refresh workspace discovery: %w", err)
	}
	execution.view = view
	execution.profiles = newProfileLimits(view)

	// Runner resource assembly starts after its per-turn policy is resolved.
	// The shared truncator is concurrency-safe, and top-level turns are serialized.
	if policy.settings != nil {
		l.truncator.MaxBytes = policy.settings.ToolResultMaxBytes(ctx)
		l.truncator.MaxLines = policy.settings.ToolResultMaxLines(ctx)
	}

	opts := coderunner.StandardOptions(coderunner.Tuning{
		Model:         policy.target.Model,
		MaxIterations: policy.maxIterations,
		ContextWindow: policy.target.Window,
		StreamIdle:    policy.streamIdle,
	})
	delivery := completionDeliveryFor(policy.target.Provider)
	opts = append(opts,
		runner.WithInferenceScope(scope),
		runner.WithSteerer(l.queue),
		runner.WithResultTruncator(l.truncator),
		runner.WithTemperature(policy.temperature),
		runner.WithModelOptions(policy.modelOptions),
	)
	if policy.target.RateCard != nil {
		opts = append(opts, runner.WithRateCard(*policy.target.RateCard))
	}
	if scope.Account != nil {
		opts = append(opts, runner.WithModelIdentity(policy.target.Provider.Name(), policy.target.Model))
	}
	if policy.autoCompact {
		opts = append(opts, runner.WithCompactor(coderunner.StandardCompactor(
			buildScopedCompactor(policy.compactEngine, policy.target.Window, policy.compactTarget, l, l.ws.Root(), scope, execution.bound.auxiliary), policy.target.Window, policy.reserve)))
	}
	if l.sink != nil {
		opts = append(opts, runner.WithSink(l.sink))
	}
	if l.toolOutputSink != nil {
		var sink runner.ToolOutputSink = l.toolOutputSink
		if l.programResults != nil && !execution.headless && (l.settings == nil || l.settings.ProgrammaticTools(ctx)) {
			sink = programResultSink{ToolOutputSink: l.toolOutputSink, live: l}
		}
		opts = append(opts, runner.WithToolOutputSink(sink))
	}

	src, reg, err := l.source(ctx, policy.target.WebSearch, execution, l.mcpExposure)
	if err != nil {
		return nil, err
	}
	var boardAccess []boardtools.Board
	if collaboration != nil {
		boardAccess = append(boardAccess, collaboration.activation.Member)
		if err := boardtools.Register(reg, collaboration.activation.Member); err != nil {
			return nil, err
		}
	}
	src = newOperationalSource(src, l.operational)
	execution.evidence = NewCompletionEvidence()
	execution.evidence.root = l.ws.OSRoot()
	group := spawn.NewGroup(
		spawn.WithMaxConcurrent(policy.spawnConcurrent),
		spawn.WithMaxRuntime(policy.spawnRuntime),
		spawn.WithCompletionBytes(l.truncator.MaxBytes),
	)
	var coordinator *tools.WorkspaceCoordinator
	if collaboration != nil {
		coordinator = collaboration.coordinator
	} else {
		coordinator = tools.NewWorkspaceCoordinator()
	}
	src = execution.coordinatedSource(src, coordinator)
	transition := &modeTransition{live: l, group: group}
	visible := newModeControlSource(NewModeFilteredSource(src, l.isPlan), transition)
	opts = append(opts, runner.WithBeforeCatalogue(transition.beforeCatalogue),
		runner.WithCataloguePrompt(l.promptFunc(view, delivery, execution.request)))
	opts = append(opts, extraOpts...)
	opts = append(opts, execution.bound.root...)
	quality := newRequestTurnQuality(l.planStore, l.isPlan, execution.evidence, execution.request)
	if delivery.Automatic() {
		opts = append(opts, runner.WithInputSource(group), runner.WithTurnQuality(quality))
	} else {
		opts = append(opts, runner.WithTurnQuality(NewAgentAwareTurnQuality(quality, group)))
	}
	var inputs *swarm.Inputs
	if collaboration != nil {
		inputs = collaboration.activation.Inputs(group)
		opts = append(opts, runner.WithInputSource(inputs))
	}
	opts = append(opts, runner.WithTools(visible))
	r := runner.New(runner.ClientFromProvider(policy.target.Provider), opts...)
	// Late-register spawn onto the base registry now that the parent runner exists
	// (the registry enumerates lazily, so it is visible to this turn's schema).
	l.registerSpawnTools(ctx, reg, r, group, coordinator, policy.target.SpawnDepth, policy.target.SpawnMaxIter, execution, boardAccess...)
	return &turn{auxiliary: execution.auxiliary, runner: r, thinking: policy.thinking, group: group, coordinator: coordinator,
		ownsCoordinator: collaboration == nil, inputs: inputs}, nil
}
