package engine

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/catalog"
	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	agentcompact "github.com/zarldev/zarlmono/zkit/agent/compact"
	"github.com/zarldev/zarlmono/zkit/agent/policy"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	boardtools "github.com/zarldev/zarlmono/zkit/agent/tools/board"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/anthropic"
	"github.com/zarldev/zarlmono/zkit/ai/llm/claudecode"
	"github.com/zarldev/zarlmono/zkit/ai/llm/deepseek"
	"github.com/zarldev/zarlmono/zkit/ai/llm/google"
	"github.com/zarldev/zarlmono/zkit/ai/llm/llamacpp"
	"github.com/zarldev/zarlmono/zkit/ai/llm/ollama"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openaicodex"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/options"
)

// spawnTarget retains a runner and its registry for the turn's construction phase.
// A zero value denotes an unavailable optional mode target.
type spawnTarget struct {
	runner   *runner.Runner
	registry *tools.Registry
}

type spawnTargets struct {
	explore, verify, implement spawnTarget
}

func (l *LiveRunner) registerSpawnTools(ctx context.Context, reg *tools.Registry, parent *runner.Runner, group *spawn.Group, coordinator *tools.WorkspaceCoordinator, maxDepth, spawnMaxIter int, execution turnExecution, boardAccess ...boardtools.Board) {
	if maxDepth <= 0 {
		return
	}
	if l.settings != nil && !l.settings.SpawnEnabled(ctx) {
		return
	}
	modes := SpawnModesConfig{}
	if l.settings != nil {
		modes = l.settings.SpawnModes(ctx)
	}
	// Build the finite set before wiring any spawn tools. Recursively building
	// each default's defaults both resets the depth budget and expands a tree
	// before a single task can run. These runners are shared within this turn,
	// just as they are shared by sibling tasks; taskscope enforces actual depth.
	targets := spawnTargets{
		explore:   l.buildDefaultSpawnTarget(ctx, group, coordinator, modes.Explore, execution, boardAccess...),
		verify:    l.buildDefaultSpawnTarget(ctx, group, coordinator, modes.Verify, execution, boardAccess...),
		implement: l.buildDefaultSpawnTarget(ctx, group, coordinator, modes.Implement, execution, boardAccess...),
	}
	l.registerSpawnTargets(ctx, reg, parent, group, coordinator, maxDepth, spawnMaxIter, modes, targets, execution, boardAccess...)
	for _, target := range [...]spawnTarget{targets.explore, targets.verify, targets.implement} {
		if target.runner != nil {
			l.registerSpawnTargets(ctx, target.registry, target.runner, group, coordinator, maxDepth, spawnMaxIter, modes, targets, execution, boardAccess...)
		}
	}
}

func (l *LiveRunner) registerSpawnTargets(ctx context.Context, reg *tools.Registry, parent *runner.Runner, group *spawn.Group, coordinator *tools.WorkspaceCoordinator, maxDepth, spawnMaxIter int, modes SpawnModesConfig, targets spawnTargets, execution turnExecution, boardAccess ...boardtools.Board) {
	awaitTimeout := 30 * time.Second
	awaitMaxTimeout := 5 * time.Minute
	if l.settings != nil {
		if seconds := l.settings.Limits(ctx).SpawnAwaitTimeout; seconds > 0 {
			awaitTimeout = time.Duration(seconds) * time.Second
		}
		if seconds := l.settings.Limits(ctx).SpawnAwaitMaxTimeout; seconds > 0 {
			awaitMaxTimeout = time.Duration(seconds) * time.Second
		} else {
			awaitMaxTimeout = 0
		}
	}
	fallback := spawn.FallbackPlanner
	if l.settings != nil {
		fallback = spawn.FallbackPolicy(l.settings.SpawnFallback(ctx))
	}
	var planner spawn.SpawnPlanner
	var candidates []spawn.AgentCandidate
	var plannerTarget auxiliaryTarget
	if l != nil {
		plannerTarget = auxiliaryTargetFromRun(l.RunTarget())
	}
	if plannerTarget.provider != nil && l.catalog != nil {
		for _, agent := range execution.view.agents {
			candidates = append(candidates, spawn.AgentCandidate{
				Name:        agent.Name,
				Description: agent.Description,
				Mode:        spawn.SpawnMode(agent.Mode),
			})
		}
		if len(candidates) > 0 {
			provider := execution.bound.auxiliary.bind(AuxiliaryAccountingPurposes.PURPOSESPAWNPLANNER, plannerTarget)
			planner = spawn.NewLLMSpawnPlanner(provider, spawn.WithPlannerInferenceScope(execution.scope, plannerTarget.model), spawn.WithPlannerObservationSink(func(ctx context.Context, o spawn.PlanObservation) {
				execution.auxiliary.observe(ctx, AuxiliaryObservation{Kind: AuxiliaryKinds.SPAWNPLANNER, Inference: o.Inference, ResponseValid: o.Valid})
			}))
		}
	}
	launch := spawn.NewAsync(parent, group,
		spawn.WithMaxDepth(maxDepth),
		spawn.WithProfileResolver(func(ctx context.Context, name string) (spawn.ResolvedProfile, error) {
			return l.resolveAgentRunner(ctx, group, coordinator, name, maxDepth, spawnMaxIter, modes, targets, execution, boardAccess...)
		}),
		spawn.WithSpawnPlannerCandidates(planner, candidates),
		spawn.WithSpawnMaxIterations(spawnMaxIter),
		spawn.WithModeToolPolicy(coderunner.SpawnModePolicyWithSandbox(l.sandbox)),
		spawn.WithDefaultAgent(spawn.SpawnModeExplore, modes.Explore.DefaultAgent),
		spawn.WithDefaultAgent(spawn.SpawnModeVerify, modes.Verify.DefaultAgent),
		spawn.WithDefaultAgent(spawn.SpawnModeImplement, modes.Implement.DefaultAgent),
		spawn.WithDefaultTarget(spawn.SpawnModeExplore, targets.explore.runner),
		spawn.WithDefaultTarget(spawn.SpawnModeVerify, targets.verify.runner),
		spawn.WithDefaultTarget(spawn.SpawnModeImplement, targets.implement.runner),
		spawn.WithModeMaxIterations(spawn.SpawnModeExplore, modes.Explore.MaxIterations),
		spawn.WithModeMaxIterations(spawn.SpawnModeVerify, modes.Verify.MaxIterations),
		spawn.WithModeMaxIterations(spawn.SpawnModeImplement, modes.Implement.MaxIterations),
		spawn.WithFallbackPolicy(fallback),
	)
	launch.Register(reg, spawn.WithAwaitTimeout(awaitTimeout), spawn.WithAwaitMaxTimeout(awaitMaxTimeout))
}

func (l *LiveRunner) buildDefaultSpawnTarget(ctx context.Context, group *spawn.Group, coordinator *tools.WorkspaceCoordinator, mode SpawnModeConfig, execution turnExecution, boardAccess ...boardtools.Board) spawnTarget {
	if mode.DefaultAgent != "" || mode.DefaultTarget.Name == "" && mode.DefaultTarget.Model == "" {
		return spawnTarget{}
	}
	target, err := l.buildAgentRunner(ctx, group, coordinator, catalog.Agent{
		Provider: mode.DefaultTarget.Name,
		Model:    mode.DefaultTarget.Model,
	}, execution, boardAccess...)
	if err != nil {
		slog.WarnContext(ctx, "spawn: default mode target unavailable", "provider", mode.DefaultTarget.Name, "model", mode.DefaultTarget.Model, "err", err)
		return spawnTarget{}
	}
	return target
}

func (l *LiveRunner) resolveAgentRunner(ctx context.Context, group *spawn.Group, coordinator *tools.WorkspaceCoordinator, name string, maxDepth, spawnMaxIter int, modes SpawnModesConfig, targets spawnTargets, execution turnExecution, boardAccess ...boardtools.Board) (spawn.ResolvedProfile, error) {
	view, mode, err := l.catalog.refreshProfiles(ctx, execution.profiles, name)
	if err != nil {
		return spawn.ResolvedProfile{}, err
	}
	execution.view = view
	target, err := l.buildAgentRunner(ctx, group, coordinator, view.agentByName[name], execution, boardAccess...)
	if err != nil {
		return spawn.ResolvedProfile{}, err
	}
	l.registerSpawnTargets(ctx, target.registry, target.runner, group, coordinator, maxDepth, spawnMaxIter, modes, targets, execution, boardAccess...)
	return spawn.ResolvedProfile{Runner: target.runner, Mode: mode}, nil
}

// PrepareChildTarget borrows the current provider with owned facts when the
// agent inherits its model. Overrides resolve their own budget and pricing.
func (l *LiveRunner) PrepareChildTarget(ctx context.Context, agent catalog.Agent) (RunTarget, error) {
	return l.prepareChildTarget(ctx, agent, l.RunTarget())
}

func (l *LiveRunner) prepareChildTarget(ctx context.Context, agent catalog.Agent, target RunTarget) (RunTarget, error) {
	model := target.Model
	if agent.Model != "" {
		model = agent.Model
	}
	if agent.Provider != "" || (agent.Model != "" && target.Spec.Name != "") {
		if l.settings == nil {
			return RunTarget{}, fmt.Errorf("agent %q needs provider rebuild but settings are unavailable", agent.Name)
		}
		spec := target.Spec
		if agent.Provider != "" {
			spec = ProviderSpec{Name: agent.Provider}
		}
		spec.Model = model
		prepared, err := l.settings.PrepareTarget(ctx, spec)
		if err != nil {
			return RunTarget{}, fmt.Errorf("agent %q provider: %w", agent.Name, err)
		}
		target.Provider, target.Model, target.Window = prepared.Provider, prepared.Spec.Model, prepared.Window
		target.Spec, target.Facts, target.RateCard = prepared.Spec, prepared.Facts, prepared.RateCard
	} else if model != target.Model {
		// An unnamed legacy provider cannot attest another model's limits or basis.
		target.Model, target.Spec.Model = model, model
		target.Facts, target.RateCard, target.Window = nil, nil, LiveContextWindow
	}
	if target.Provider == nil {
		return RunTarget{}, fmt.Errorf("agent %q has no provider", agent.Name)
	}
	return target, nil
}

func (l *LiveRunner) buildAgentRunner(ctx context.Context, group *spawn.Group, coordinator *tools.WorkspaceCoordinator, agent catalog.Agent, execution turnExecution, boardAccess ...boardtools.Board) (spawnTarget, error) {
	scope := execution.scope
	parent := l.RunTarget()
	target, err := l.prepareChildTarget(ctx, agent, parent)
	if err != nil {
		return spawnTarget{}, err
	}
	prov, model, window := target.Provider, target.Model, target.Window
	webSearch := target.WebSearch
	reserve, maxIter, spawnMaxIter := target.Reserve, target.MaxIter, target.SpawnMaxIter
	settings := l.settings
	maxIter = resolveSpawnMaxIterations(spawnMaxIter, agent.MaxIterations, maxIter)
	if reserve <= 0 {
		reserve = liveReserveTokens
	}

	engine := agentcompact.EngineTiered
	compactTarget := auxiliaryTargetFromRun(parent)
	var streamIdle time.Duration
	if settings != nil {
		engine = settings.CompactEngine(ctx)
		compactTarget, _ = settings.resolveCompactor(ctx, compactTarget)
		streamIdle = settings.ResponseTimeout(ctx)
	}

	opts := coderunner.StandardOptions(coderunner.Tuning{
		Model:         model,
		MaxIterations: maxIter,
		ContextWindow: window,
		StreamIdle:    streamIdle,
	})
	delivery := completionDeliveryFor(prov)
	opts = append(opts,
		spawnRunnerPromptOption(l, execution.view, agent, delivery, execution.request),
		runner.WithModelIdentity(prov.Name(), model),
		runner.WithInferenceScope(scope),
		runner.WithCompactor(coderunner.StandardCompactor(
			// Empty wsRoot: a sub-agent handover reseeds its own context but
			// does not write a file (sub-agents run unattended and would spam
			// the handovers dir).
			buildScopedCompactor(engine, window, compactTarget, l, "", scope, execution.bound.auxiliary), window, reserve)),
		runner.WithResultTruncator(l.truncator),
		// Sub-agent iterations feed the same cockpit context graph.
		runner.WithContextBreakdown(),
	)
	if delivery.Automatic() {
		opts = append(opts, runner.WithInputSource(group))
	} else {
		opts = append(opts, runner.WithTurnQuality(NewAgentAwareTurnQuality(nil, group)))
	}
	if target.RateCard != nil {
		opts = append(opts, runner.WithRateCard(*target.RateCard))
	}
	if execution.bound.child != nil {
		opts = append(opts, runner.WithSink(execution.bound.child(target)))
	} else if l.sink != nil {
		opts = append(opts, runner.WithSink(l.sink))
	}
	// Dedicated children share raw history with the parent, not its authority
	// to shorten model output and issue durable retrieval handles.
	if l.toolOutputSink != nil {
		opts = append(opts, runner.WithToolOutputSink(l.toolOutputSink))
	}
	execution.delegated = true
	execution.loop = coderunner.NewLoopGuard(l.ws, l.isPlan, true)
	opts = append(opts, runner.WithBatchGuard(execution.loop))
	src, reg, err := l.source(ctx, webSearch, execution, l.childMCPExposure())
	if err != nil {
		return spawnTarget{}, err
	}
	if len(boardAccess) != 0 {
		if err := boardtools.Register(reg, boardAccess[0]); err != nil {
			return spawnTarget{}, err
		}
	}
	src = coderunner.CoordinateWorkspace(src, coordinator)
	visible := NewModeFilteredSource(src, l.isPlan)
	opts = append(opts, runner.WithTools(visible))
	r := runner.New(runner.ClientFromProvider(prov), opts...)
	return spawnTarget{runner: r, registry: reg}, nil
}

func spawnRunnerPromptOption(l *LiveRunner, view discoveryView, agent catalog.Agent, delivery runner.DeliveryCapability, request policy.RequestPolicy) options.Option[runner.Runner] {
	if agent.Name == "" {
		return runner.WithCataloguePrompt(l.promptFunc(view, delivery, request))
	}
	return runner.WithCataloguePrompt(l.agentPromptFunc(view, agent, delivery, request))
}

func completionDeliveryFor(provider llm.Provider) runner.DeliveryCapability {
	mode := runner.DeliveryExplicit
	if receivesAutomaticCompletion(provider) {
		mode = runner.DeliveryAutomatic
	}
	return runner.DeliveryCapability{Mode: mode}
}

func receivesAutomaticCompletion(provider llm.Provider) bool {
	// Registry local/custom routes use llm.Named around a concrete adapter.
	// Inspect that adapter, not the mutable route name, for delivery behavior.
	if wrapper, ok := provider.(interface{ Unwrap() llm.Provider }); ok {
		return receivesAutomaticCompletion(wrapper.Unwrap())
	}
	switch provider.(type) {
	case *openai.Provider, *anthropic.Provider, *google.Provider, *llamacpp.Provider, *ollama.Provider, *deepseek.Provider, *claudecode.Provider, *openaicodex.Provider:
		return true
	default:
		return false
	}
}

// ResolveSpawnMaxIterations resolves the sub-agent iteration limit in precedence order.
func ResolveSpawnMaxIterations(host, profile, fallback int) int {
	return resolveSpawnMaxIterations(host, profile, fallback)
}

func resolveSpawnMaxIterations(host, profile, fallback int) int {
	if host > 0 {
		return host
	}
	if profile > 0 {
		return profile
	}
	if fallback > 0 {
		return fallback
	}
	return 20
}
