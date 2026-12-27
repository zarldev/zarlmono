package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/home"
	agentcompact "github.com/zarldev/zarlmono/zkit/agent/compact"
	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/hitl"
	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	programtools "github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/ai/tools/dynamic"
	"github.com/zarldev/zarlmono/zkit/ai/tools/fetch"
	"github.com/zarldev/zarlmono/zkit/options"
)

const (
	LiveContextWindow = 32768 // sizes the compactor (tokens)
	liveReserveTokens = 512   // held back from the window
)

// LiveSink is what the live engine needs from its event sink: the runner's
// event stream plus the diff-recorder and plan side-channels. The TUI's
// *teasink.Sink satisfies it; defining it here keeps the engine free of the
// bubbletea-coupled concrete sink.
type LiveSink interface {
	runner.EventSink
	DiffEvent(diffrecorder.DiffEvent)
	PlanUpdated(taskID string, plan code.Plan)
}

// planEmitter is the slice of LiveSink the plan store needs.
type planEmitter interface {
	PlanUpdated(taskID string, plan code.Plan)
}

type nopLiveSink struct{ runner.NopSink }

func (nopLiveSink) DiffEvent(diffrecorder.DiffEvent) {}
func (nopLiveSink) PlanUpdated(string, code.Plan)    {}

var _ LiveSink = nopLiveSink{}

// LiveRunner builds and drives real agent runs against a provider, delivering
// events through the sink. Construct one, wire its sink to the program
// (sink.SetSend(program.Send)), then hand it to the TUI's run handler.
//
// It uses coderunner's standard code tool set plus the production guardrail
// chain (shell, logging, skill-hint, decompose, fanout, test-edit, improvement)
// and the diff recorder — the same core assembly swebench drives, so that
// shared behaviour can't drift. The surrounding tool surface and the
// advisory-vs-strict test-edit policy are configured per consumer (interactive
// is advisory; headless/eval is strict). A context cache threads model messages across
// turns, and a pressure-gated compactor keeps long chats inside the window.
type LiveRunner struct {
	ws                code.Workspace
	sink              LiveSink
	auxiliaryObserved func(context.Context, AuxiliaryObservation)
	context           ContextCache
	queue             *queueState
	admission         runtimeAdmission
	// publication excludes readers while a reserved restore publishes context,
	// target, plan and operational state. Lock order: context.mu (when needed),
	// publication, then component locks. Never hold it while waiting for a turn.
	publication sync.Mutex
	// inferenceMu guards bounded, redacted auxiliary metadata retained for inspection.
	inferenceMu       sync.Mutex
	inferenceMetadata []inference.InferenceMetadataSnapshot

	// mu guards the hot-swappable run target. A turn snapshots target under the
	// lock at start, so an update takes effect on the next turn.
	mu              sync.Mutex
	target          RunTarget
	promptProfile   PromptProfile
	readOnly        bool
	modeGeneration  uint64
	renderedControl requestControlObservation
	// historyBuffers retain only uncommitted replay batches until the session FIFO
	// retries them. Access is under mu; each buffer serializes its own writes.
	historyBuffers map[string]*sessionHistoryBuffer
	// programOutputs is captured by all sources in the current activation.
	// Replacement permanently closes it before publishing a new capability.
	programOutputs *programtools.OutputStore

	// turnCancel cancels the context driving the current turn's runner.Run.
	// Set under mu before entering the run loop, cleared under mu on exit.
	// Nil when no turn is in flight — safe for the TUI to call unconditionally.
	turnCancel context.CancelFunc
	turnDone   chan struct{}
	// closing is a one-way lifecycle transition. shutdownDone is created by the
	// first Close call; one owned goroutine waits for the active turn, then closes
	// dependencies and publishes shutdownErr to every Close caller.
	closing      bool
	shutdownDone chan struct{}
	shutdownErr  error

	// settings is the prefs handle used to resolve the compaction engine (and
	// its optional LLM provider/model) live at turn start. nil keeps the
	// default tiered compactor.
	settings *Settings
	// approval is an optional host-owned exact-operation approval policy.
	approval hitl.Policy
	// unattended explicitly selects the power-user profile: mutations are
	// authorized without per-operation confirmation, subject to all other
	// manifest, scope, guardrail, and workflow restrictions.
	unattended bool

	// toolOutputSink persists full, untruncated tool results for the history
	// viewer. nil disables capture.
	toolOutputSink        *ToolOutputSink
	programForegroundBash bool
	programResults        *programResults

	// planStore is an engine-side adapter for update_plan: SetPlan pushes a
	// PlanUpdatedMsg through the sink so the TUI writes the canonical Session.Plan,
	// while retaining a runner-local copy for executive compaction. UI panes must
	// read Session.Plan, not this adapter.
	planStore *livePlanStore

	// catalog is the live skills/agents/hooks snapshot used by prompts,
	// skill_load, list_* tools, skill-hint guardrails, named agent_spawn
	// routing, and the per-turn hook guardrail.
	catalog *RuntimeCatalog

	// operational records bounded session-wide file touches and tool counts for
	// executive/handover compaction state. It stays engine-owned so headless and
	// TUI runs produce the same briefing without Bubble Tea state.
	operational *operationalState

	// truncator tail-caps oversized tool results and spills the full text to
	// disk so a follow-up bash can grep it. One shared instance across every
	// turn-runner and sub-agent runner (it's concurrency-safe), owned here and
	// Cleanup'd in Close so spills don't accumulate in TempDir.
	truncator *runner.SpillingTruncator

	// earlyStopCommand, when set, turns a headless run into a "keep going
	// until this command passes" loop: the harness watcher runs it
	// (diff-gated, in the workspace root) and stops the attempt the moment it
	// exits zero. Empty disables early stop. Snapshotted per run under mu.
	earlyStopCommand []string

	// verifyCommand + verifyAttempts arm the headless verified re-drive
	// loop: after each attempt the command runs as the world-checking
	// oracle (coderunner.CommandGoal); a non-zero exit feeds its output
	// back and re-drives with the full transcript, up to verifyAttempts.
	// Empty command or attempts <= 1 keeps the single-shot shape.
	verifyCommand  string
	verifyAttempts int

	// pm provides borrowed background-process access (bash background=true,
	// bash_output, stop_process, list_processes). Shared across turns so a
	// server started in one turn is visible/stoppable in the next. The
	// composition root owns its lifecycle; LiveRunner never closes it. nil
	// registers bash without process management (foreground only).
	pm *code.ProcessManager

	// sandbox confines shell commands (foreground bash here, background
	// via pm's own copy) behind the kernel allow-list. nil runs
	// unsandboxed — pre-sandbox behaviour.
	sandbox code.Sandboxer
	// toolEnv is appended to bash subprocess environments (foreground and
	// background), e.g. sudo askpass integration.
	toolEnv map[string]string

	// mcp holds live MCP server connections, bound to mcpHost. Persistent so a
	// server connected in one turn stays connected; its discovered tools are
	// merged into each turn's registry. nil disables mcp_connect/disconnect/list.
	// computer owns the lazy browser session backing computer_observe and
	// computer_act. The session is process-local and closed with the LiveRunner.
	computer *liveComputer
	// fetchTool owns the reusable browser renderer used by web_fetch fallbacks.
	// It persists across per-turn registries and closes with the LiveRunner.
	fetchTool *fetch.WebFetchTool

	mcp         *dynamic.MCPRegistry
	mcpHost     *tools.Registry
	mcpExposure *dynamic.MCPExposure
}

// WithSettings configures live preference resolution.
func WithSettings(s *Settings) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.settings = s }
}

// WithApprovalPolicy configures host approval for operations whose resolved
// request policy requires confirmation. A nil policy preserves descriptive-only
// confirmation for compatibility.
func WithApprovalPolicy(approval hitl.Policy) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.approval = approval }
}

// WithUnattendedExecution selects the explicit power-user execution profile.
// It removes confirmation for otherwise-authorized mutations; it cannot widen
// read-only tasks, PLAN mode, tool manifests, workspace scope, or guardrails.
func WithUnattendedExecution() options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.unattended = true }
}

// WithToolOutputSink configures full tool-result capture to the session's
// tool-output store. nil (the default) disables capture.
func WithToolOutputSink(s *ToolOutputSink) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.toolOutputSink = s }
}

// WithProcessManager configures borrowed background-process access. The caller
// must close the manager after LiveRunner has drained.
func WithProcessManager(pm *code.ProcessManager) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.pm = pm }
}

// WithSandbox configures foreground shell confinement.
func WithSandbox(sb code.Sandboxer) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.sandbox = sb }
}

// WithToolEnvironment configures copied subprocess environment additions.
func WithToolEnvironment(env map[string]string) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.toolEnv = cloneStringMap(env) }
}

// WithMCP configures the persistent MCP registry and discovered-tool host.
func WithMCP(reg *dynamic.MCPRegistry, host *tools.Registry) options.Option[LiveRunner] {
	return func(l *LiveRunner) {
		l.mcp, l.mcpHost = reg, host
		l.mcpExposure = dynamic.NewMCPExposure(reg)
	}
}

// WithComputerSessionFactory overrides browser-session construction.
func WithComputerSessionFactory(factory ComputerSessionFactory) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.computer.newSession = factory }
}

// WithComputerHeadless forces the reusable computer browser to run headlessly.
func WithComputerHeadless(headless bool) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.computer.forceHeadless = headless }
}

// WithLiveSink overrides the no-op event sink. Passing nil is invalid.
func WithLiveSink(s LiveSink) options.Option[LiveRunner] {
	if s == nil {
		panic("engine: nil live sink")
	}
	return func(l *LiveRunner) { l.sink, l.planStore.sink = s, s }
}

// NewLiveRunner wires the provider, workspace, and sink for live runs. The
// compactor window defaults to LiveContextWindow until SetContextWindow
// overrides it with the provider's real window.
func NewLiveRunner(prov llm.Provider, ws code.Workspace, model string, opts ...options.Option[LiveRunner]) *LiveRunner {
	l := &LiveRunner{
		ws: ws,
		target: RunTarget{
			Provider: prov,
			Spec:     ProviderSpec{Model: model},
			Model:    model,
			Window:   LiveContextWindow,
		},
		promptProfile:     PromptProfiles.LEAN,
		planStore:         newLivePlanStore(),
		catalog:           &RuntimeCatalog{},
		truncator:         &runner.SpillingTruncator{Prefix: "zarlcode-"},
		operational:       newOperationalState(),
		fetchTool:         fetch.New(),
		sink:              nopLiveSink{},
		auxiliaryObserved: ignoreAuxiliaryObservation,
		programOutputs:    programtools.NewOutputStore(),
	}
	l.queue = newQueueState(&l.admission)
	l.computer = &liveComputer{owner: l}
	for _, opt := range opts {
		opt(l)
	}
	l.planStore.sink = l.sink
	_, _ = l.catalog.refreshDiscovery(context.Background(), ws.Root())
	return l
}

// AttachMCP attaches the registry whose notifier already targets this runner's
// queue. It is a composition-time lifecycle transition required by that cycle.
func (l *LiveRunner) AttachMCP(reg *dynamic.MCPRegistry, host *tools.Registry) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.mu.Lock()
	l.mcp, l.mcpHost = reg, host
	l.mcpExposure = dynamic.NewMCPExposure(reg)
	l.mu.Unlock()
}

// Plan satisfies agentcompact.StateProvider for the executive engine, surfacing the
// live update_plan state so the briefing can carry the current step list.
func (l *LiveRunner) Plan() []agentcompact.PlanStep {
	if l == nil || l.planStore == nil {
		return nil
	}
	l.publication.Lock()
	defer l.publication.Unlock()
	plan := l.planStore.GetPlan()
	out := make([]agentcompact.PlanStep, 0, len(plan.Steps))
	for _, s := range plan.Steps {
		out = append(out, agentcompact.PlanStep{Title: s.Text, Status: s.Status.String()})
	}
	return out
}

// WorkingFiles returns the bounded, oldest-to-newest snapshot of files touched
// by successful tool calls in this session. Repeated paths move to the tail with
// their latest action.
func (l *LiveRunner) WorkingFiles() []agentcompact.FileTouch {
	if l == nil || l.operational == nil {
		return nil
	}
	l.publication.Lock()
	defer l.publication.Unlock()
	return l.operational.workingFiles()
}

// TopTools returns session-wide tool counts ordered by count descending and
// then name. Executive rendering applies its own display cap.
func (l *LiveRunner) TopTools() []agentcompact.ToolUsage {
	if l == nil || l.operational == nil {
		return nil
	}
	l.publication.Lock()
	defer l.publication.Unlock()
	return l.operational.topTools()
}

// Verification returns the latest foreground verification command observed in
// this session.
func (l *LiveRunner) Verification() *agentcompact.VerificationState {
	if l == nil || l.operational == nil {
		return nil
	}
	l.publication.Lock()
	defer l.publication.Unlock()
	return l.operational.verificationState()
}

// RecordOperationalResult records one dispatched tool result in session operational state.
// It is intended for integrations that dispatch tools outside the runner's wrapped source.
func (l *LiveRunner) RecordOperationalResult(call tools.ToolCall, result *tools.ToolResult, dispatchErr error) {
	if l == nil || l.operational == nil {
		return
	}
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.operational.record(call, result, dispatchErr)
}

// UnresolvedFailures returns the bounded latest unresolved tool failures.
func (l *LiveRunner) UnresolvedFailures() []agentcompact.FailureState {
	if l == nil || l.operational == nil {
		return nil
	}
	l.publication.Lock()
	defer l.publication.Unlock()
	return l.operational.unresolvedFailures()
}

// buildLiveCompactor builds the compactor for the resolved engine. summary /
// executive need an LLM provider; without one they fall back to tiered so a
// misconfigured engine never breaks compaction. structural and tiered are
// no-LLM; anything unknown is tiered (the quiet progressive default).
func buildLiveCompactor(engine string, window int, prov llm.Provider, model string, state agentcompact.StateProvider, wsRoot string) agentcompact.Compactor {
	switch engine {
	case "structural":
		return agentcompact.NewStructural()
	case "summary":
		if prov != nil {
			return agentcompact.NewSummary(prov, model)
		}
	case "executive":
		if prov != nil {
			return agentcompact.NewExecutive(prov, model, state)
		}
	case "handover":
		if prov != nil {
			return agentcompact.NewHandover(prov, model, state, handoverWriter(wsRoot))
		}
	}
	return agentcompact.NewTiered(window)
}

// handoverWriter persists a handover document under <wsRoot>/.zarlcode/handovers
// as a timestamped markdown file, returning its path. Empty wsRoot (or a nil
// return) leaves the handover in-context only — the reseed still works, just
// without a durable artifact.
func handoverWriter(wsRoot string) agentcompact.HandoverWriter {
	if wsRoot == "" {
		return nil
	}
	return func(_ context.Context, doc string) (string, error) {
		dir := filepath.Join(home.WorkspaceDir(wsRoot), "handovers")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return "", fmt.Errorf("handovers dir: %w", err)
		}
		path := filepath.Join(dir, time.Now().Format("2006-01-02-150405")+".md")
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			return "", fmt.Errorf("write %q: %w", path, err)
		}
		return path, nil
	}
}

// QueueInput appends user text to the live-turn injection queue. The running
// top-level runner drains it between iterations via runner.WithSteerer.
func (l *LiveRunner) QueueInput(text string) int {
	if l == nil || l.queue == nil {
		return 0
	}
	n, _ := l.queue.Append(text)
	return n
}

func (l *LiveRunner) popQueuedInput() (llm.Message, bool) {
	if l == nil || l.queue == nil {
		return llm.Message{}, false
	}
	return l.queue.Pop()
}

// ContextSnapshot returns a copy of the compactable LLM context cache.
func (l *LiveRunner) ContextSnapshot() []llm.Message {
	if l == nil {
		return nil
	}
	l.context.mu.Lock()
	defer l.context.mu.Unlock()
	l.publication.Lock()
	defer l.publication.Unlock()
	return cloneMessages(l.context.context)
}

// RestoreContext replaces the compactable LLM context cache.
func (l *LiveRunner) RestoreContext(contextCache []llm.Message) {
	if l == nil {
		return
	}
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.restoreLegacyContext(contextCache, false)
}

// ClearContext clears the conversation and session-local MCP selection hints.
func (l *LiveRunner) ClearContext() {
	if l == nil {
		return
	}
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.restoreLegacyContext(nil, true)
}

// SetPlanMode toggles PLAN mode on the next dispatch / turn. PLAN restricts
// the runner to read-only tools and swaps in a planning prompt. Read live by
// the source filter, so flipping mid-run takes effect on the next tool call.
func (l *LiveRunner) SetPlanMode(on bool) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.mu.Lock()
	l.target.Plan = on || l.readOnly
	l.modeGeneration++
	l.mu.Unlock()
}

// workflowPhase reports the current host-owned workflow phase. It is kept
// separate from tool manifests and delegated profile modes.
func (l *LiveRunner) workflowPhase() WorkflowPhase {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.target.Plan || l.readOnly {
		return WorkflowPlan
	}
	return WorkflowExecute
}

// isPlan reports whether the current workflow phase is PLAN (read by the
// mode-filtered source on each dispatch).
func (l *LiveRunner) isPlan() bool {
	return l.workflowPhase().IsPlan()
}

// SetContextWindow overrides the compactor's context window (tokens) — set
// it to the provider's real window so compaction fires at the true budget,
// not the conservative default. Ignored for non-positive values.
func (l *LiveRunner) SetContextWindow(tokens int) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	if tokens > 0 {
		l.mu.Lock()
		l.target.Window = tokens
		l.target.Facts = nil
		l.target.RateCard = nil
		l.mu.Unlock()
	}
}

// SetWebSearch installs the web_search tool, built by the composition root
// from the resolved backend + key. nil leaves web_search unregistered.
// Snapshotted per turn like the run target.
func (l *LiveRunner) SetWebSearch(tool tools.Tool) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.mu.Lock()
	l.target.WebSearch = tool
	l.mu.Unlock()
}

// SetLimits applies the run-budget settings (reserve tokens, max iterations,
// sub-agent spawn max iterations, sub-agent spawn depth) from the settings
// pane. reserve/maxIter/spawnMaxIter zero keep the compiled-in defaults;
// spawnDepth 0 disables spawning, >0 caps recursion at that depth.
// Snapshotted per turn like the rest of the run target.
func (l *LiveRunner) SetLimits(reserve, maxIter, spawnMaxIter, spawnDepth int) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.mu.Lock()
	l.target.Reserve = reserve
	l.target.MaxIter = maxIter
	l.target.SpawnMaxIter = spawnMaxIter
	l.target.SpawnDepth = spawnDepth
	l.mu.Unlock()
}

// SetEarlyStopCommand configures the headless early-stop check: a command run
// (diff-gated) in the workspace root whose zero exit stops the attempt early.
// A nil/empty slice disables it. Copied so the caller can't mutate it under
// the lock; snapshotted again per run.
func (l *LiveRunner) SetEarlyStopCommand(cmd []string) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.mu.Lock()
	l.earlyStopCommand = append([]string(nil), cmd...)
	l.mu.Unlock()
}

// SetVerifyLoop configures the headless verified re-drive: cmd is the shell
// command that acts as the verification oracle (run via `sh -c` in the
// workspace root), attempts caps the agent attempts. Empty cmd or
// attempts <= 1 disables the loop. Snapshotted per run like the run target.
func (l *LiveRunner) SetVerifyLoop(cmd string, attempts int) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.mu.Lock()
	l.verifyCommand = strings.TrimSpace(cmd)
	l.verifyAttempts = attempts
	l.mu.Unlock()
}

// SetProvider hot-swaps the run target — the provider built for the newly
// selected backend + its model. Used by the settings overlay so a provider
// change takes effect without a restart; the next turn picks it up.
func (l *LiveRunner) SetProvider(prov llm.Provider, model string) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	if prov == nil {
		return
	}
	l.mu.Lock()
	l.target.Provider = prov
	l.target.Facts = nil
	l.target.RateCard = nil
	l.target.Model = model
	l.target.Spec.Model = model
	l.mu.Unlock()
}

// SetProviderSpec hot-swaps the run target and records the resolved provider
// spec, so named agents that only override `model` can rebuild the active
// backend with that model.
func (l *LiveRunner) SetProviderSpec(prov llm.Provider, spec ProviderSpec) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	if prov == nil {
		return
	}
	l.mu.Lock()
	l.target.Provider = prov
	l.target.Facts = nil
	l.target.RateCard = nil
	l.target.Model = spec.Model
	l.target.Spec = spec
	l.mu.Unlock()
}

// ApplyTarget atomically updates provider identity and context-window policy.
func (l *LiveRunner) ApplyTarget(update TargetUpdate) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	if update.Provider == nil {
		return
	}
	l.mu.Lock()
	l.target.Provider = update.Provider
	l.target.Facts, l.target.RateCard = cloneTargetBasis(update.Facts, update.RateCard)
	l.target.Model = update.Spec.Model
	l.target.Spec = update.Spec
	if update.Window > 0 {
		l.target.Window = update.Window
	}
	l.mu.Unlock()
}

// SetModel updates only the model name on the current provider.
// The change takes effect on the next turn without a rebuild.
func (l *LiveRunner) SetModel(name string) {
	if !l.admission.enter() {
		return
	}
	defer l.admission.leave()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.target.Model = name
	l.target.Facts = nil
	l.target.RateCard = nil
	l.target.Spec.Model = name
}

// CancelTurn cancels the context driving the current turn's runner.Run.
// Safe to call from any goroutine; a nil or already-fired cancel is a no-op.
// Returns true when a turn was in flight and the cancel was delivered.
func (l *LiveRunner) CancelTurn() bool {
	if !l.admission.enter() {
		return false
	}
	defer l.admission.leave()
	l.mu.Lock()
	cancel := l.turnCancel
	l.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}
