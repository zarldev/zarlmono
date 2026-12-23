// Package tui is the agent TUI: bubbletea v2 + ultraviolet, built
// around the code runner (zkit/agent/runner). It is a single tea.Model
// that paints panes onto a uv.ScreenBuffer via Draw(scr, area); panes
// are imperative structs the root draws directly, with no per-pane
// Update loop. Runner events arrive as tea messages via the teasink
// event spine and land in the run timeline.
package tui

import (
	"context"
	"maps"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

// UI is the sole bubbletea v2 model. Per-pane state lives in imperative
// sub-structs the root drives directly; they do not implement tea.Model.
type UI struct {
	width            int
	height           int
	canvas           uv.ScreenBuffer // owned by the serial Update/View loop; reused at a stable size
	layout           uiLayout
	timeline         *timeline
	graphics         *terminalGraphics
	timelineGraphics string // rebuilt by Draw; never part of the styled text grid
	composer         composer
	inputStarted     time.Time
	lastInputFrame   time.Duration
	// inputHistory is the in-memory prompt history for the editor pane. historyPos
	// is an index into inputHistory while browsing, or len(inputHistory) when the
	// user is editing a fresh draft; historyDraft preserves that fresh draft while
	// Up/Down navigates prior submissions.
	inputHistory []string
	historyPos   int
	historyDraft string
	overlay      overlay
	// intro is the full-screen fresh-start surface: first prompt plus a picker
	// for saved sessions in this workspace. Nil after the user starts/resumes.
	intro *introPane
	// contextView tracks the full-screen ctrl+l live-context surface: active tab,
	// per-tab scroll offsets, and any tab-local cursors. It replaces the old
	// single dashboardScroll field now that the context view is tabbed.
	contextView         contextViewState
	inspectionOperation *inspectionOperation
	inspectionClosed    bool
	inspectionVisible   *inspectionView
	inspectionDemand    foregroundInspectionDemand
	// sidebarScroll is a wrapped-row offset, independent of transcript browsing.
	sidebarScroll    int
	sidebarPlanCache sidebarPlanCache
	// frame counts animation ticks; ticking guards a single in-flight tick
	// loop. Both drive the streaming pulse on the cockpit gauge while a run
	// is live; they idle (no ticks scheduled) when nothing is running.
	frame   int
	ticking bool
	// runFn launches a live run for a submitted prompt; nil means the
	// composer just echoes prompts locally (no runner wired).
	runFn              func(prompt string) tea.Cmd
	ctx                context.Context
	pendingAttachments []pendingAttachment

	// settings is the persistence handle (prefs + provider registry) the
	// settings overlay reads and writes. nil disables the overlay.
	settings *engine.Settings
	// live is the run target; held so a provider change in the settings
	// overlay can re-point it (SetProvider) without a restart.
	live                *engine.LiveRunner
	liveSink            *teasink.Sink
	liveOperation       *liveTurnOperation
	manualCompaction    *manualCompaction
	foreground          *foregroundSwarm
	liveGeneration      uint64
	unsavedTurnError    error // persistence failure does not retain turn admission
	completedBoundary   *completedSessionBoundary
	sessionRetry        *sessionSaveRetry
	durableDraftText    string
	settledTurnID       string
	settledWatermark    uint64
	initialContinuation rewind.InitialContinuation
	exactResume         bool                     // protected heads require the versioned, strict resume envelope
	rewindRecovery      string                   // committed child whose runtime publication needs restart
	sourceConflict      bool                     // competing durable state requires reload before more writes
	sourceBaseline      db.SessionContentVersion // loaded atomically; advanced only by local receipts
	initialActive       string                   // active pointer observed when this source was selected
	initialActiveErr    error                    // observation failures must not become an absent pointer
	// appliedReasoning / appliedWindow are the build-affecting definition
	// fields the live provider was last built with (reasoning policy and the
	// declared context window). They aren't part of ProviderSpec, so
	// maybeRepoint compares them to detect an edit and rebuild.
	appliedReasoning llm.ReasoningHistory
	appliedWindow    int
	// routeProtocols is owned by the serial UI loop, not provider build commands.
	routeProtocols map[routeProtocolKey]routeProtocolChange
	routeCaches    map[routeProtocolKey]routeCacheChange
	// widthMethod is how we measure grapheme width when laying out the
	// canvas. It mirrors bubbletea's renderer: WcWidth by default, switched
	// to GraphemeWidth once the terminal reports mode 2027 (Unicode core)
	// support. Our canvas must match the renderer's method or emoji-width
	// disagreements shift one pane row into its neighbour.
	widthMethod ansi.Method

	// session holds the shared mutable state that runner events update and
	// panes read. Set during Create; nil only in tests that call New() directly.
	session *Session

	// askpass serves sudo -A password requests from bash subprocesses. Nil when
	// the sudo_askpass setting is off.
	askpass *AskpassServer

	// prRefreshPending marks that a git/gh tool ran during the live turn, so the
	// PR card is re-fetched when the turn ends rather than per tool call.
	prRefreshPending bool

	// Panes — imperative rendering regions driven by the shell.
	headerPane *headerPane
	statusPane *statusPane
	// startupFailure is a full-screen fatal launch surface shown when zarlcode
	// can initialize the shell UI but cannot finish startup (for example an
	// invalid workspace-scoped provider config). Non-nil disables the normal
	// cockpit and exits on enter/esc.
	startupFailure         *startupFailurePane
	repointSeq             uint64
	pendingTarget          *prefs.ModelSelection
	oauthSeq               uint64
	modeTarget             modeTargetLifecycle
	scheduledModeTargetCmd tea.Cmd
	oauthOperation         *oauthOperation
	// startupCmd holds non-critical initialization that should begin only after
	// Bubble Tea can render the first frame. The command is owned and cancelled
	// by the program context.
	startupCmd                tea.Cmd
	startupMCPCmd             tea.Cmd
	startupReady              bool
	startupPrompt             string
	startupAttachments        []llm.ContentPart
	startupAttachmentMetadata []attachmentMetadata

	// Draft persistence is driven entirely by the Bubble Tea update loop. Each
	// composer mutation advances the generation so stale debounce messages are
	// ignored; at most one store command is in flight at a time.
	draftGeneration              uint64
	transcriptGeneration         uint64
	transcriptPersisted          uint64
	transcriptPersistedSessionID string
	rejectedDraftJSON            []byte
	lastSessionPersistError      string
	draftScheduleSuppressed      bool
	sessionPersistQueue          []sessionPersistOp
	sessionPersistRunning        bool
	sessionPersistCurrent        *sessionPersistOp
	beforeProcessing             time.Duration // exponentially weighted, session-local, excluding writer wait
	persistenceClosed            bool
}

type contextViewTab int

const (
	contextViewTabOverview contextViewTab = iota
	contextViewTabContext
	contextViewTabPrompt
	contextViewTabTools
	contextViewTabEvents
	contextViewTabCount
)

var contextViewTabNames = []string{"overview", "context", "prompt", "tools", "events"}

type contextViewState struct {
	tab        contextViewTab
	scroll     [contextViewTabCount]int
	inspection *inspectionView
}

func (s *contextViewState) activeScroll() int {
	if s == nil {
		return 0
	}
	return s.scroll[s.tab]
}

func (s *contextViewState) setActiveScroll(v int) {
	if s == nil {
		return
	}
	s.scroll[s.tab] = v
}

func (s *contextViewState) scrollActiveBy(delta int) {
	if s == nil || delta == 0 {
		return
	}
	s.scroll[s.tab] += delta
	if s.scroll[s.tab] < 0 {
		s.scroll[s.tab] = 0
	}
}

func (s *contextViewState) setTab(tab contextViewTab) {
	if s == nil {
		return
	}
	if tab < 0 || tab >= contextViewTabCount {
		tab = contextViewTabOverview
	}
	s.tab = tab
}

func (s *contextViewState) nextTab() { s.setTab((s.tab + 1) % contextViewTabCount) }

func (s *contextViewState) prevTab() {
	s.setTab((s.tab + contextViewTabCount - 1) % contextViewTabCount)
}

// SetRunFn wires the live-run launcher invoked when the user submits a
// prompt. The standalone cmd sets this after building the runner factory.
func (m *UI) SetRunFn(fn func(prompt string) tea.Cmd) { m.runFn = fn }

func (m *UI) cancelLiveTurnForQuit() {
	if m.live != nil {
		m.live.CancelTurn()
	}
}

func (m *UI) SetStartupFailure(wsRoot, title, err string) {
	m.startupFailure = newStartupFailurePane(shortenHome(wsRoot), title, err)
}

// SetOnboarding keeps the intro screen in first-run setup. When blocked, only
// settings can make the provider usable; otherwise Enter accepts the local
// defaults without submitting a model request.
func (m *UI) SetOnboarding(detail string, blocked bool) {
	if m.intro == nil {
		m.intro = newIntroPane(m.session.Workspace, nil, m.session.Provider, m.session.Model)
	}
	m.intro.setupRequired = true
	m.intro.setupBlocked = blocked
	m.intro.setupError = strings.TrimSpace(detail)
	if blocked {
		m.intro.provider = ""
		m.intro.model = ""
	} else {
		current := m.session.ActiveProviderSpec()
		m.intro.provider = current.Name
		m.intro.model = current.Model
	}
}

func (m *UI) appContext() context.Context {
	if m != nil && m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

// SetLiveRunner wires the live runner as the prompt handler AND keeps a
// reference so a provider change in the settings overlay can re-point it
// mid-session (see maybeRepoint).
func (m *UI) SetLiveRunner(l *engine.LiveRunner) {
	m.live = l
	m.runFn = func(prompt string) tea.Cmd {
		return m.runLiveTurn(prompt, nil)
	}
}

// SetProviderContext records the env-derived fallback spec and the currently
// active spec, so the settings overlay can detect a provider change and
// re-point the live runner on close.
func (m *UI) SetProviderContext(fallback, current engine.ProviderSpec) {
	m.session.SetProviderContext(fallback, current)
	m.session.SetActiveProviderSpec(current)
}

// SetProvider records the active provider name (e.g. "llamacpp", "anthropic")
// for the cockpit's identity section, and whether it's a local/unmetered
// backend (drives the COST label). Empty hides the provider row.
func (m *UI) SetProvider(name string) {
	m.session.SetProviderDisplay(name)
}

// togglePlan flips PLAN mode: the live runner switches to a read-only tool
// surface + planning prompt, and the UI repaints in the PlanMode tint. The
// flag is read live by the runner, so toggling mid-turn gates the next tool.
func (m *UI) togglePlan() {
	before := m.session.PlanMode
	planMode := m.session.TogglePlanMode()
	if m.live != nil {
		m.live.SetPlanMode(planMode)
		applied := m.live.AppliedMode()
		m.session.PlanMode = applied.Plan
		if applied.Plan != before {
			m.scheduledModeTargetCmd = m.requestModeTarget(applied.Plan, applied.Generation)
		}
	}
}

// SetWorkspace sets the workspace path (~-shortened), git branch (if any), and
// model name. The workspace/branch render in the state sidebar; the model also
// appears in the timeline title. Resolving the model name seeds the cockpit's
// best-effort token pricing (overridable via SetPricing).
func (m *UI) SetWorkspace(root, model string) {
	m.session.SetWorkspace(root, model)
}

// SetPricing overrides the cockpit's per-1k (input, output) USD token price.
// Use it when the exact rate is known and the name-matched default is wrong
// or missing.
func (m *UI) SetPricing(inPer1k, outPer1k float64) {
	m.session.SetPricing(inPer1k, outPer1k)
}

// openModelQuickPick pushes the cross-provider model picker. Its callback only
// stages a selection; closing the picker starts the root-owned build-first switch.
func (m *UI) openModelQuickPick() tea.Cmd {
	current := m.session.ActiveProviderSpec()
	var provNames []string
	if m.settings != nil && m.settings.Registry != nil {
		for _, def := range m.settings.Registry.All() {
			provNames = append(provNames, def.Name)
		}
	}
	if len(provNames) == 0 {
		provNames = []string{current.Name}
	}

	cache := make(map[string][]string, len(m.session.ModelCache))
	maps.Copy(cache, m.session.ModelCache)

	m.pendingTarget = nil
	picker := newModelQuickPick(provNames, cache, current.Name, m.session.Model, func(prov, model string) {
		selection := prefs.ModelSelection{Provider: prov, Model: model}
		m.pendingTarget = &selection
	}, m.settings, m.appContext(), func(err error) {
		m.session.SetErrorToast("reasoning effort: " + err.Error())
	})
	m.overlay.push(picker)
	if _, ok := m.session.ModelCache[current.Name]; !ok {
		return m.fetchModelsCmd(current.Name)
	}
	return nil
}

// SetModelChoices seeds the model picker's in-memory choices for a provider.
// Embedders can use it when model discovery has already completed elsewhere.
func (m *UI) SetModelChoices(provider string, models []string) {
	m.session.CacheModels(provider, models)
}

// SetSettings wires the persistence handle so the settings overlay (ctrl+s)
// can read and write preferences. Nil leaves the overlay unavailable.
// Also resolves the confirm_quit setting.
func (m *UI) SetSettings(s *engine.Settings) {
	m.settings = s
	m.observeInitialActive()
	m.session.SetConfirmQuit(s.ConfirmQuit(m.appContext()))
	if s != nil && s.Registry != nil {
		m.session.SetModelMeta(s.Registry)
	}
}

// handleQuit returns a quit command, optionally showing a confirmation
// dialog first when confirm_quit is enabled.
func (m *UI) handleQuit() tea.Cmd {
	if m.sessionLossRisk() {
		m.openSessionRecovery(true)
		return nil
	}
	if m.session.ConfirmQuit {
		m.overlay.push(newQuitConfirmDialog())
		return nil
	}
	m.cancelLiveTurnForQuit()
	m.cancelOAuthOperation(false)
	return tea.Quit
}

// SetContextWindow overrides the cockpit gauge's denominator (the model's
// usable context window, in tokens). Defaults to the live runner's window.
func (m *UI) SetContextWindow(tokens int) {
	m.session.SetContextWindow(tokens)
}

// SetPressureConfig records the compaction pressure threshold (window - reserve)
// so the context bar can draw a marker at the trigger point and the headline can
// show "compact at ~Xk". Pass window=0 to hide the pressure indicator.
func (m *UI) SetPressureConfig(window, reserve int) {
	m.session.SetPressureConfig(window, reserve)
}

// New constructs the v2 UI model. The cockpit gauge defaults to the live
// runner's context window so the fill fraction is meaningful from the first
// turn even before the consumer overrides it.
func New() *UI {
	s := NewSession("", "", "")
	m := &UI{
		ctx:        context.Background(),
		timeline:   newTimeline(),
		session:    s,
		headerPane: newHeaderPane(s),
		statusPane: newStatusPane(s, nil),
	}
	m.startupReady = true
	m.statusPane.input = m.composer.text
	m.statusPane.settlement = m.liveSettlementStatus
	s.Run = RunState{window: engine.LiveContextWindow}
	return m
}

// Init implements tea.Model. Non-critical startup work runs as Bubble Tea
// commands so the first frame is not blocked by external services.
func (m *UI) Init() tea.Cmd {
	return tea.Batch(m.fetchPRCmd(), m.startupCmd, m.startupMCPCmd, m.transcriptPersistenceCmd(), m.initialModeTarget(), m.appearanceTick())
}

// Update implements tea.Model. Resize recomputes the layout rects; esc stops
// a running turn while ctrl+c handles quitting. Runner events (teasink
// messages) are handled here too.
func (m *UI) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteMsg:
		m.inputStarted = time.Now()
	}
	inputLen := len(m.composer.value)
	model, cmd := m.update(msg)
	cmd = tea.Batch(cmd, m.inspectionCmd())
	if persist := m.transcriptPersistenceCmd(); persist != nil {
		cmd = tea.Batch(cmd, persist)
	}
	if routeCmd := m.scheduledModeTargetCmd; routeCmd != nil {
		m.scheduledModeTargetCmd = nil
		cmd = tea.Batch(cmd, routeCmd)
	}
	cmd = tea.Batch(cmd, m.readyStartupPrompt())
	if m.graphics != nil {
		_, raw := msg.(tea.RawMsg)
		_, key := msg.(tea.KeyPressMsg)
		// Inserting or deleting text already wakes the renderer. Let its View
		// publish the new layout once. Image-only changes still need an eager
		// layout and an explicit write when the text diff is empty.
		textChanged := key && len(m.composer.value) != inputLen
		if !raw && !textChanged {
			m.View()
			cmd = tea.Batch(cmd, m.graphics.refreshCmd())
		}
	}
	return model, cmd
}

// Runtime setters cannot publish while discovery holds a reservation.
// Keep edits and foreground submit available, but don't open settings,
// model pickers or their palette shortcuts until the worker drains.
func (m *UI) reloadBlocksShortcut(msg tea.Msg) bool {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok || m.inspectionOperation == nil || !m.inspectionOperation.reload {
		return false
	}
	switch key.String() {
	case "ctrl+s", "ctrl+e", "ctrl+t", "ctrl+k", "shift+tab":
		return true
	}
	return false
}

func (m *UI) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.reloadBlocksShortcut(msg) {
		return m, m.reloadBusy()
	}
	if result, ok := msg.(discoveryReloadedMsg); ok {
		return m, m.receiveReload(result)
	}
	if result, ok := msg.(inspectionLoadedMsg); ok {
		cmd := m.receiveInspection(result)
		return m, cmd
	}
	if _, ok := msg.(frameMsg); ok {
		m.frame++
		if m.session.Run.Running {
			return m, tick() // keep breathing while the turn is live
		}
		m.ticking = false // run ended — let the loop die
		return m, nil
	}
	if _, ok := msg.(settingsTickMsg); ok {
		// A slow heartbeat that runs only while the full-screen settings
		// surface is open, purely so an idle footer toast ages out on time.
		if m.overlay.coversScreen() {
			return m, settingsTick()
		}
		return m, nil
	}
	if _, ok := msg.(appearanceTickMsg); ok {
		return m, tea.Batch(m.appearanceRefreshCmd(), m.appearanceTick())
	}
	if value, ok := msg.(appearancePollResult); ok {
		m.receiveAppearance(value)
		return m, nil
	}
	if cmd, ok := m.handleDraftPersistenceMsg(msg); ok {
		return m, cmd
	}
	if _, ok := msg.(mainToastMsg); ok {
		return m, nil // redraw so the status-bar toast ages out
	}
	if ok, cmd := m.handleRunnerMsg(msg); ok {
		// Kick a single animation loop the moment a run goes live; the loop
		// re-schedules itself via frameMsg and stops when running clears.
		if m.session.Run.Running && !m.ticking {
			m.ticking = true
			if cmd != nil {
				return m, tea.Batch(cmd, tick())
			}
			return m, tick()
		}
		return m, cmd
	}
	switch msg := msg.(type) {
	case foregroundSwarmActivationMsg:
		return m, m.handleForegroundSwarmActivation(msg)
	case foregroundSwarmStoppedMsg:
		m.handleForegroundSwarmStopped(msg)
		return m, m.toastExpiryCmd()
	case settledLiveTurnMsg:
		return m, m.handleSettledLiveTurn(msg)
	case liveTurnFinishedMsg:
		m.session.reconcileTopLevelRun()
		return m, m.saveSessionCmd()
	case credentialVaultResultMsg:
		return m, m.handleCredentialVaultResult(msg)
	case askpassPromptMsg:
		m.overlay.push(newAskpassDialog(msg.Prompt, msg.Reply))
		return m, nil
	case manualReturned:
		return m, m.finishManual(msg.op)
	case compactNowFinishedMsg:
		m.applyCompactNowFinished(msg)
		return m, m.toastExpiryCmd()
	case compactNowFailedMsg:
		m.session.SetErrorToast("compact: " + msg.Error)
		return m, m.toastExpiryCmd()
	case processKillResultMsg:
		return m, m.handleProcessKillResult(msg)
	case introSessionRenamedMsg:
		m.applyIntroSessionRenamed(msg)
		return m, nil
	case introSessionPinnedMsg:
		m.applyIntroSessionPinned(msg)
		return m, nil
	case introSessionDeletedMsg:
		m.applyIntroSessionDeleted(msg)
		return m, nil
	case introSessionConflictMsg:
		m.refreshSessionConflict(msg)
		return m, nil
	case introSessionDeleteFailedMsg:
		if m.intro != nil {
			m.intro.err = msg.Error
		}
		return m, nil
	case introSessionRenameFailedMsg:
		if m.intro != nil {
			m.intro.err = msg.Error
		}
		return m, nil
	case introSessionPinFailedMsg:
		if m.intro != nil {
			m.intro.err = msg.Error
		}
		return m, nil
	case sessionSaveFailedMsg:
		m.session.SetErrorToast("session save: " + msg.Error)
		return m, m.toastExpiryCmd()
	case sessionClearFailedMsg:
		m.session.SetErrorToast("clear: " + msg.Error)
		return m, m.toastExpiryCmd()
	case clipboardWriteResultMsg:
		return m, m.applyClipboardWriteResult(msg)
	case sessionExportedMsg:
		m.session.SetSuccessToast("exported " + msg.Path)
		return m, m.toastExpiryCmd()
	case sessionExportFailedMsg:
		m.session.SetErrorToast("export: " + msg.Error)
		return m, m.toastExpiryCmd()
	case startupReadyMsg:
		m.applyStartupMetadata(msg)
		m.startupReady = true
		return m, m.initialModeTarget()
	}
	if m.handleOAuthMsg(msg) {
		return m, nil
	}
	if ok, cmd := m.handleCatalogEditMsg(msg); ok {
		return m, tea.Batch(cmd, m.toastExpiryCmd())
	}
	if cmd, ok := m.handleFileViewerMsg(msg); ok {
		return m, cmd
	}
	if m.handleModelsMsg(msg) {
		return m, nil
	}
	if m.handleServiceResult(msg) {
		return m, nil
	}
	if m.handlePRMsg(msg) {
		return m, nil
	}
	if m.handleMouse(msg) { // wheel scroll + scrollbar click on the transcript
		return m, nil
	}
	if m.handleRepointMsg(msg) {
		return m, m.toastExpiryCmd()
	}
	if cmd, ok := m.handleComposerInputMsg(msg); ok {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		oldTimelineWidth := m.timeline.viewWidth
		m.width, m.height = msg.Width, msg.Height
		m.recomputeLayout()
		g := transcriptGeometry(m.layout.main)
		m.timeline.reflowBrowse(oldTimelineWidth, g.content.Dx(), g.content.Dy())
	case tea.ModeReportMsg:
		// Mirror bubbletea's renderer: when the terminal reports mode 2027
		// (Unicode core) support, both it and the renderer use grapheme
		// width, so our canvas must too (cf. tea.go eventLoop).
		if msg.Mode == ansi.ModeUnicodeCore {
			switch msg.Value {
			case ansi.ModeReset, ansi.ModeSet, ansi.ModePermanentlySet:
				m.widthMethod = ansi.GraphemeWidth
			}
		}
	}
	return m, nil
}

func (m *UI) recomputeLayout() {
	if m.width <= 0 || m.height <= 0 {
		m.layout = uiLayout{}
		return
	}
	m.layout = computeLayoutWithEditorLinesAndSidebar(
		m.width,
		m.height,
		m.composer.displayLineCount(m.width),
		!m.session.StateSidebarHidden,
	)
}

// View implements tea.Model. It reuses an owned screen buffer, paints the
// pane rects into it via Draw, and hands the flattened content back to
// bubbletea. Alt-screen and mouse mode are set on the View — bubbletea
// v2 has no WithAltScreen program option; per-View fields replace it.
func (m *UI) View() tea.View {
	var v tea.View
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = m.sessionDisplayName() + " — " + appDisplayName
	if m.width <= 0 || m.height <= 0 {
		if m.graphics != nil {
			m.graphics.publish("", "")
		}
		return v
	}
	if m.canvas.RenderBuffer == nil || m.canvas.Width() != m.width || m.canvas.Height() != m.height {
		m.canvas = uv.NewScreenBuffer(m.width, m.height)
	} else {
		m.canvas.Clear()
	}
	m.canvas.Method = m.widthMethod // match the renderer's negotiated width method
	m.Draw(m.canvas, m.canvas.Bounds())
	v.Content = strings.ReplaceAll(m.canvas.Render(), "\r\n", "\n")
	if m.graphics != nil {
		frame := m.timelineGraphics
		if m.overlay.active() {
			frame = "" // even a partial dialog must not be covered by images
			if fv, ok := m.overlay.top().(*fileViewer); ok {
				frame = fv.kittyGraphicsOverlay()
			}
		}
		m.graphics.publish(frame, v.Content)
	}
	if !m.inputStarted.IsZero() {
		m.lastInputFrame = time.Since(m.inputStarted)
		m.inputStarted = time.Time{}
	}
	return v
}
