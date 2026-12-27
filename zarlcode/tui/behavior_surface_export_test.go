package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/guardrails"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
)

// SetApplicationContext supplies the launch-owned context for lifecycle tests.
func (m *UI) SetApplicationContext(ctx context.Context) { m.ctx = ctx }

// SetupLaunchLogging exposes the launch logger lifecycle for external tests.
func SetupLaunchLogging() (string, io.Closer) { return setupLaunchLogging() }

// RenderCockpitLines renders the cockpit body at the requested content width.
func (m *UI) RenderCockpitLines(width int) []string {
	return m.cockpitLines(width)
}

// RefreshProviderPricing applies the current registry-backed billing classification.
func (m *UI) RefreshProviderPricing() {
	m.session.ApplyProviderCostBasis(m.session.ActiveProviderSpec())
}

// SetPlanMode selects the durable workflow mode and schedules its configured target.
func (m *UI) SetPlanMode(enabled bool) {
	before := m.session.PlanMode
	m.session.PlanMode = enabled
	if m.live == nil {
		return
	}
	m.live.SetPlanMode(enabled)
	applied := m.live.AppliedMode()
	m.session.PlanMode = applied.Plan
	if applied.Plan != before {
		m.scheduledModeTargetCmd = m.requestModeTarget(applied.Plan, applied.Generation)
	}
}

// SetPlan replaces the structured plan rendered by the planning pane.
func (m *UI) SetPlan(plan code.Plan) { m.session.Plan = plan }

// Submit sends text through the same queue-or-run path as the composer.
func (m *UI) Submit(text string) tea.Cmd { return m.submit(text) }

// AttachFile attaches a workspace text file through the production path.
func (m *UI) AttachFile(path string) error { return m.attachFilePath(path) }

// AttachImage attaches an image through the production path.
func (m *UI) AttachImage(path string) error {
	_, err := m.attachImagePath(path)
	return err
}

// StartSubmittedTurn applies the top-level start event that durably records input.
func (m *UI) StartSubmittedTurn(taskID, prompt string) {
	effect := m.session.applyConversationStarted(teasink.ConversationStartedMsg{
		TaskID: taskID, Prompt: prompt,
	}, time.Now())
	m.timeline.addUserWithAttachments(effect.PromptToRender, effect.Attachments)
}

// SetRunning controls whether user input is queued for the active run.
func (m *UI) SetRunning(running bool) { m.session.Run.Running = running }

// SetStartupCommand replaces the required startup metadata command.
func (m *UI) SetStartupCommand(cmd tea.Cmd) { m.startupCmd = cmd }

// SetStartupReady controls whether the first prompt may start immediately.
func (m *UI) SetStartupReady(ready bool) { m.startupReady = ready }

// StartupPrompt returns the prompt waiting for required startup work.
func (m *UI) StartupPrompt() string { return m.startupPrompt }

// ApplyStartupReady applies the production startup-ready transition.
func (m *UI) ApplyStartupReady() tea.Cmd {
	_, cmd := m.Update(startupReadyMsg{})
	return cmd
}

// ApplyLimits refreshes the live runner limits from persisted settings.
func (m *UI) ApplyLimits() { m.applyLimits() }

// RepointProvider applies a resolved provider target to the live session.
func (m *UI) RepointProvider(prov llm.Provider, spec engine.ProviderSpec, window int, err error) bool {
	return m.handleRepointMsg(providerRepointedMsg{prov: prov, spec: spec, window: window, err: err})
}

// SwitchTarget starts the production build-first provider/model transition.
func (m *UI) SwitchTarget(selection prefs.ModelSelection) tea.Cmd {
	return m.switchTarget(selection, nil)
}

// ToastText returns the current status notification.
func (m *UI) ToastText() string { return m.session.Toast }

// ResumeSavedSession loads one persisted session through the production resume path.
func (m *UI) ResumeSavedSession(ctx context.Context, id string) error {
	return m.resumeSession(ctx, id)
}

// ResumeSavedSessionTarget loads one persisted session and requests its saved
// provider/model through the production build-first transition. The boolean
// reports whether the saved session contained a complete target.
func (m *UI) ResumeSavedSessionTarget(ctx context.Context, id string) (tea.Cmd, bool, error) {
	if m.settings == nil || m.settings.Store == nil {
		return nil, false, errors.New("session store unavailable")
	}
	saved, err := loadSavedSession(ctx, m.settings.Store, id, m.settings.WorkspaceRoot())
	if err != nil {
		return nil, false, err
	}
	requested := saved.Provider != "" && saved.Model != ""
	cmd, err := m.restoreSavedSession(saved, requested)
	return cmd, requested, err
}

// ActiveProviderSpec returns the provider target currently shown by the session.
func (m *UI) ActiveProviderSpec() engine.ProviderSpec { return m.session.ActiveProviderSpec() }

// LaunchQueuedTurnForTest promotes the current queue head through the production path.
func (m *UI) LaunchQueuedTurnForTest() tea.Cmd { return m.launchQueuedTurn() }

// AddTranscriptMessages appends semantic messages through the live transcript path.
func (m *UI) AddTranscriptMessages(messages []llm.Message) {
	for i, message := range messages {
		switch message.Role {
		case llm.RoleUser:
			if message.Observation.Version != 0 {
				m.timeline.addNotice(message.Content)
				continue
			}
			m.timeline.addUser(message.Content)
		case llm.RoleAssistant:
			taskID := fmt.Sprintf("test-transcript-%d", i)
			m.timeline.startTurn(taskID, 0)
			m.timeline.appendContent(taskID, 0, message.Content)
			m.timeline.endTurn(taskID)
		}
	}
}

// SetToast records an informational status notification.
func (m *UI) SetToast(msg string) { m.session.SetToast(msg) }

// SetSuccessToast records a successful status notification.
func (m *UI) SetSuccessToast(msg string) { m.session.SetSuccessToast(msg) }

// SetErrorToast records a failed status notification.
func (m *UI) SetErrorToast(msg string) { m.session.SetErrorToast(msg) }

// SetSessionIdentity records the persisted session identity used by session utilities.
func (m *UI) SetSessionIdentity(id, label string, manual bool, startedAt time.Time) {
	m.session.SetIdentity(id, label, manual, startedAt)
}

// OpenToolHistory opens the session's persisted tool-output viewer.
func (m *UI) OpenToolHistory(store *db.Store, sessionID string) {
	m.settings = &engine.Settings{Store: store}
	m.session.ID = sessionID
	m.overlay.push(newToolHistory(m.appContext(), store, sessionID))
}

// ToolHistorySelection returns the selected tool call ID and its zero-based index.
func (m *UI) ToolHistorySelection() (string, int) {
	h, ok := m.overlay.top().(*toolHistory)
	if !ok || len(h.summaries) == 0 {
		return "", 0
	}
	return h.summaries[h.cursor].ToolCallID, h.cursor
}

// SessionIdentity returns the current persisted session identity.
func (m *UI) SessionIdentity() string { return m.session.ID }

// SetTransientStorageFailureForTest seeds completed-turn recovery state for
// external-package tests without exposing production recovery internals.
func (m *UI) SetTransientStorageFailureForTest(sessionID, message string) {
	m.session.ID = sessionID
	m.unsavedTurnError = errors.New(message)
	m.completedBoundary = &completedSessionBoundary{
		sessionID: sessionID,
		snapshot:  &sessionSnapshot{record: db.SessionRecord{ID: sessionID}},
	}
}

// SessionSaveRetryReasonForTest reports the user-facing retry state.
func (m *UI) SessionSaveRetryReasonForTest() string { return m.sessionSaveRetryReason() }

// SessionSaveRetryAvailableForTest reports whether retry is currently offered.
func (m *UI) SessionSaveRetryAvailableForTest() bool { return m.sessionSaveRetryUnavailable() == "" }

// RenderSparkline renders the cockpit's uncoloured single-row sparkline.
func RenderSparkline(vals []float64, width int, normMax float64) string {
	return sparkline(vals, width, normMax, "", "", nil)
}

// RenderStackedBar renders an uncoloured proportional bar from matching weights and glyphs.
func RenderStackedBar(weights []float64, glyphs []rune, width int) string {
	segs := make([]barSeg, 0, min(len(weights), len(glyphs)))
	for i := 0; i < len(weights) && i < len(glyphs); i++ {
		segs = append(segs, barSeg{weight: weights[i], glyph: glyphs[i]})
	}
	return stackedBar(segs, width)
}

// MarkCockpitThreshold replaces the visible bar cell at col with the pressure marker.
func MarkCockpitThreshold(bar string, col int) string { return markThreshold(bar, col) }

// FormatCockpitCount formats a compact cockpit count.
func FormatCockpitCount(n int) string { return fmtCount(n) }

// FormatCockpitDuration formats a compact cockpit duration.
func FormatCockpitDuration(d time.Duration) string { return fmtDuration(d) }

// FormatCockpitUSD formats a compact cockpit dollar amount.
func FormatCockpitUSD(v float64) string { return fmtUSD(v) }

// RenderUtilitySurface renders the shared open master/detail utility chrome.
func RenderUtilitySurface(width, height, navWidth int, title string, tabs []string, active int, summary string) string {
	buf := uv.NewScreenBuffer(width, height)
	layout, ok := drawUtilitySplitPane(buf, buf.Bounds(), navWidth)
	if !ok {
		return ""
	}
	drawOverlayContext(buf, layout, overlayTopBar(title, tabs, active, summary, layout.Context.Dx()), palette.Border)
	return buf.Render()
}

// RenderFooterToast renders a themed status notification for the requested semantic tone.
func RenderFooterToast(text, tone string) string {
	var t toastTone
	switch strings.ToLower(tone) {
	case "success":
		t = toastSuccess
	case "error":
		t = toastError
	case "warning":
		t = toastWarn
	}
	return renderFooterToast(text, t)
}

// RenderTypedToolResult renders a structured tool result using the transcript's typed-result presentation.
func RenderTypedToolResult(width int, toolName, fallbackText string, data any) []string {
	return renderTypedToolResult(width, contentBlock{kind: contentToolResult, toolName: toolName, text: fallbackText, data: data})
}

// StatusLooksLikeError reports whether status text receives the error toast treatment.
func StatusLooksLikeError(status string) bool { return isErrorStatus(status) }

// RuneWidth returns the width used by the uncoloured cockpit primitive tests.
func RuneWidth(s string) int { return utf8.RuneCountInString(s) }

// GuardrailSummary renders the configured guardrail summary shown by the inspector.
func GuardrailSummary(deps guardrails.Deps) string { return guardrailSummary(deps) }

// ListWindow computes the visible list range and overflow indicators.
func ListWindow(cursor, n, rows int) (int, int, bool, bool) {
	return listWindow(cursor, n, rows)
}

// WindowAroundCursor computes a cursor-containing list range.
func WindowAroundCursor(cursor, n, rows int) (int, int) {
	return windowAroundCursor(cursor, n, rows)
}

// ResolveMCPAuthToken exposes startup credential resolution to black-box tests.
func ResolveMCPAuthToken(ctx context.Context, settings *engine.Settings, name string) (string, bool, error) {
	resolved, err := resolveMCPAuthToken(ctx, settings, name, true)
	return resolved.token, resolved.outcome == mcpAuthBearer, err
}

// ConnectConfiguredMCPServers exposes startup connection scheduling to black-box tests.
func ConnectConfiguredMCPServers(
	ctx context.Context,
	settings *engine.Settings,
	connect func(context.Context, db.MCPServerRow, string) error,
) {
	connectConfiguredMCPServersWith(ctx, settings, connect)
}

// RunHeadlessWithConfiguredMCP exposes the headless startup ordering to black-box tests.
func RunHeadlessWithConfiguredMCP(
	ctx context.Context,
	settings *engine.Settings,
	connect func(context.Context, db.MCPServerRow, string) error,
	run func() int,
) int {
	return runHeadlessAfterMCPSetup(ctx, settings, connect, run)
}

// PersistMCPServer exposes MCP configuration persistence to black-box tests.
func PersistMCPServer(ctx context.Context, settings *engine.Settings, row db.MCPServerRow, authToken string) error {
	return persistMCPServer(ctx, settings, row, authToken)
}

// MCPAddFormHarness drives the real MCP add form from black-box tests.
type MCPAddFormHarness struct {
	pane *mcpPane
	ui   *UI
}

// NewMCPAddFormHarness opens the actual MCP add form for a configured UI.
func NewMCPAddFormHarness(ctx context.Context, ui *UI, settings *engine.Settings) *MCPAddFormHarness {
	pane := newMCPPane(ctx, settings)
	pane.adding = true
	return &MCPAddFormHarness{pane: pane, ui: ui}
}

// Fill replaces all six add-form fields: name, transport, command, args, URL, token.
func (h *MCPAddFormHarness) Fill(fields [6]string) {
	h.pane.addEds = [6]composer{}
	for i, field := range fields {
		h.pane.addEds[i].insert(field)
	}
	h.pane.addIdx = len(h.pane.addEds) - 1
}

// Submit runs the real form submission and dispatches its resulting UI action.
func (h *MCPAddFormHarness) Submit() tea.Cmd {
	return h.ui.handleAction(h.pane.submitAdd())
}

// View renders the actual add form.
func (h *MCPAddFormHarness) View() string { return strings.Join(h.pane.addFormLines(), "\n") }

// Status returns the form's latest persistence result.
func (h *MCPAddFormHarness) Status() string { return h.pane.status }

// Adding reports whether the form remains open.
func (h *MCPAddFormHarness) Adding() bool { return h.pane.adding }

// AuthRequired reports the sticky bearer-token intent retained across failures.
func (h *MCPAddFormHarness) AuthRequired() bool { return h.pane.addAuthRequired }

// Token returns the current token composer value so tests can assert clearing.
func (h *MCPAddFormHarness) Token() string { return h.pane.addEds[len(h.pane.addEds)-1].text() }

// MCPAuthKeyProvider returns the vault provider key used for an MCP server token.
func MCPAuthKeyProvider(name string) string { return mcpAuthKeyProvider(name) }

// FormatRateLimit formats a rate-limit error for display.
func FormatRateLimit(err *llm.RateLimitError) string { return formatRateLimit(err) }

// ContentKind selects a transcript content presentation.
type ContentKind uint8

const (
	ContentPlain ContentKind = iota
	ContentMarkdown
	ContentCode
	ContentDiff
	ContentToolResult
)

// ContentTone selects a transcript content tone.
type ContentTone uint8

const (
	ContentToneDefault ContentTone = iota
	ContentToneMuted
)

// Content describes a renderable transcript block.
type Content struct {
	Kind               ContentKind
	Text               string
	ToolName           string
	Hint               string
	Data               any
	Parts              []llm.ContentPart
	Syntax             string
	Rail               string
	BodyPrefix         string
	FirstPrefix        string
	ContinuationPrefix string
	CacheKey           string
	MaxLines           int
	LineNumbers        bool
	StripANSI          bool
	Tone               ContentTone
}

// RenderContent renders a transcript content block.
func RenderContent(width int, c Content) []string {
	kinds := [...]contentKind{contentPlain, contentMarkdown, contentCode, contentDiff, contentToolResult}
	kind := contentPlain
	if int(c.Kind) < len(kinds) {
		kind = kinds[c.Kind]
	}
	return renderContentBlock(width, contentBlock{
		kind: kind, text: c.Text, toolName: c.ToolName, hint: c.Hint, syntax: c.Syntax,
		data: prepareToolResultPresentation(c.Data, c.Parts, false),
		rail: c.Rail, bodyPrefix: c.BodyPrefix, firstPrefix: c.FirstPrefix,
		continuationPrefix: c.ContinuationPrefix, cacheKey: c.CacheKey,
		maxLines: c.MaxLines, lineNumbers: c.LineNumbers, stripANSI: c.StripANSI,
		tone: contentTone(c.Tone),
	})
}

// FindSafeMarkdownBoundary returns the largest prefix safe to render while streaming.
func FindSafeMarkdownBoundary(content string) int { return findSafeMarkdownBoundary(content) }

// StreamingMarkdown incrementally renders markdown while retaining stable prefixes.
type StreamingMarkdown struct{ state streamingMarkdown }

// Render renders the current complete streaming prefix.
func (s *StreamingMarkdown) Render(content string, width int) string {
	return s.state.render(content, width)
}

// StablePrefix returns the prefix retained across incremental renders.
func (s *StreamingMarkdown) StablePrefix() string { return s.state.stablePrefix }

// ToolArgHint returns the compact transcript hint for a tool invocation.
func ToolArgHint(name string, params map[string]any) string { return toolArgHint(name, params) }

// RenderThinking renders a completed, expanded reasoning block.
func RenderThinking(width int, text string) []string {
	return (&thinkingItem{text: text, expanded: true, done: true}).render(width)
}

// OpenThemePicker opens the live-preview theme switcher.
func (m *UI) OpenThemePicker() {
	m.overlay.push(newThemePicker())
}

// StartFreshSession dismisses the intro into a fresh session for behavior tests.
func (m *UI) StartFreshSession(prompt string) tea.Cmd { return m.dismissIntroFresh(prompt) }

// ComposerText returns the editor's current source text.
func (m *UI) ComposerText() string { return m.composer.text() }

// OpenIntro opens the fresh-session prompt surface for workspace.
func (m *UI) OpenIntro(workspace string) { m.intro = newIntroPane(workspace, nil, "", "") }

// IntroPrompt returns the fresh-session prompt's current source text.
func (m *UI) IntroPrompt() string {
	if m.intro == nil {
		return ""
	}
	return string(m.intro.prompt)
}

// RenderPRLine renders pull-request state for the sidebar.
func RenderPRLine(pr *PRInfo) string { return prLine(pr) }

// AddTranscriptUser appends a user-authored message to the visible transcript.
func (m *UI) AddTranscriptUser(text string) { m.timeline.addUser(text) }

// RenderTranscript renders the transcript viewport at the requested dimensions.
func (m *UI) RenderTranscript(width, height int) []string {
	m.timeline.viewWidth, m.timeline.viewHeight = width, height
	return m.timeline.renderViewport(width, height)
}

// OpenDiffBrowser opens the session working-set diff browser.
func (m *UI) OpenDiffBrowser(ws *WorkingSet) {
	m.overlay.push(newDiffBrowser(ws))
}

// ForceTranscriptPersist snapshots the canonical thread into the serialized persistence queue.
func (m *UI) ForceTranscriptPersist() tea.Cmd { return m.persistTranscriptNow() }

// ScheduleTranscriptPersist schedules a debounced canonical-thread write.
func (m *UI) ScheduleTranscriptPersist() tea.Cmd { return m.scheduleTranscriptPersist() }

// AddPartialTranscript appends an unfinished turn without scheduling persistence.
func (m *UI) AddPartialTranscript(taskID, prompt, content string) {
	m.timeline.addUser(prompt)
	m.timeline.startTurn(taskID, 0)
	m.timeline.appendContent(taskID, 0, content)
}

// HandleTranscriptDebounce applies a transcript debounce message for generation.
func (m *UI) HandleTranscriptDebounce(generation uint64) tea.Cmd {
	cmd, _ := m.handleDraftPersistenceMsg(transcriptDebounceMsg{Generation: generation})
	return cmd
}

// TranscriptGeneration returns the current stream persistence generation.
func (m *UI) TranscriptGeneration() uint64 { return m.transcriptGeneration }

// QueueTranscriptPersist snapshots the canonical thread without starting the command.
func (m *UI) QueueTranscriptPersist() {
	m.sessionPersistRunning = true
	m.persistTranscriptNow()
	m.sessionPersistRunning = false
}

// SessionPersistQueueKinds returns the current queued operation kinds for tests.
func (m *UI) SessionPersistQueueKinds() []string {
	kinds := make([]string, len(m.sessionPersistQueue))
	for i, op := range m.sessionPersistQueue {
		switch op.kind {
		case sessionPersistDraft:
			kinds[i] = "draft"
		case sessionPersistClearDraft:
			kinds[i] = "clear-draft"
		case sessionPersistTranscript:
			kinds[i] = "transcript"
		case sessionPersistFull:
			kinds[i] = "commit"
		case sessionPersistDelete:
			kinds[i] = "delete"
		}
	}
	return kinds
}

// QueueLatestTranscriptPersist queues the current transcript without starting it.
func (m *UI) QueueLatestTranscriptPersist() {
	m.sessionPersistRunning = true
	m.persistTranscriptNow()
	m.sessionPersistRunning = false
}

// QueueDeletePersist queues a delete barrier without starting it.
func (m *UI) QueueDeletePersist(sessionID string) {
	running := m.sessionPersistRunning
	m.sessionPersistRunning = true
	m.enqueueSessionPersist(sessionPersistOp{kind: sessionPersistDelete, oldID: sessionID})
	m.sessionPersistRunning = running
}

// StartTranscriptPersistWithoutDelivering starts one transcript command and
// discards its Bubble Tea message after the store write completes.
func (m *UI) StartTranscriptPersistWithoutDelivering() tea.Cmd {
	cmd := m.persistTranscriptNow()
	return func() tea.Msg {
		cmd()
		return nil
	}
}

// StartBlockingTranscriptPersist starts a transcript write through a test gate.
func (m *UI) StartBlockingTranscriptPersist(started chan<- struct{}, release <-chan struct{}, result error, early ...chan<- tea.Msg) tea.Cmd {
	op := sessionPersistOp{kind: sessionPersistTranscript, generation: m.transcriptGeneration, done: make(chan sessionPersistedMsg, 1), completed: make(chan struct{}), claimed: new(atomic.Bool)}
	m.sessionPersistCurrent = &op
	m.sessionPersistRunning = true
	return func() tea.Msg {
		if !op.claimed.CompareAndSwap(false, true) {
			return nil
		}
		close(started)
		msg := sessionPersistedMsg{kind: op.kind, generation: op.generation, err: result, operation: op.done}
		if len(early) != 0 {
			early[0] <- msg
		}
		<-release
		close(op.completed)
		op.done <- msg
		close(op.done)
		return msg
	}
}

// QueueCommitBarrier queues a terminal barrier for the current transcript generation.
func (m *UI) QueueCommitBarrier() {
	m.sessionPersistRunning = true
	m.enqueueSessionPersist(sessionPersistOp{
		kind: sessionPersistFull, generation: m.transcriptGeneration,
		snapshot: &sessionSnapshot{record: db.SessionRecord{ID: m.session.ID}},
	})
	m.sessionPersistRunning = false
}

// QueueTranscriptGeneration queues a synthetic transcript generation for barrier tests.
func (m *UI) QueueTranscriptGeneration(generation uint64) {
	m.sessionPersistRunning = true
	m.enqueueSessionPersist(sessionPersistOp{
		kind: sessionPersistTranscript, generation: generation,
		transcript: &transcriptSnapshot{update: db.TranscriptUpdate{SessionID: m.session.ID}},
	})
	m.sessionPersistRunning = false
}

// TranscriptText returns persisted entry payloads as text for black-box assertions.
func TranscriptText(saved db.SessionTranscript) string {
	var out strings.Builder
	for _, entry := range saved.Entries {
		out.Write(entry.PayloadJSON)
		out.WriteByte('\n')
	}
	return out.String()
}

// CanonicalThread returns the canonical thread for behavior tests.
func (m *UI) CanonicalThread() transcript.Thread { return m.timeline.thread.Thread() }

// PersistedTranscriptRevision returns the last acknowledged thread revision.
func (m *UI) PersistedTranscriptRevision() uint64 { return m.transcriptPersisted }

// ReplayTranscriptEvents reduces semantic transcript events into the live projection.
func (m *UI) ReplayTranscriptEvents(events ...any) {
	for _, event := range events {
		switch event := event.(type) {
		case transcript.UserSubmitted:
			m.timeline.addUserTranscript(event.Text, event.Attachments)
		case transcript.TurnStarted:
			m.timeline.startTurn(event.TurnID, 0)
		case transcript.AssistantDelta:
			m.timeline.appendContent(event.TurnID, 0, event.Delta)
		case transcript.AssistantSegmentFinished:
			m.timeline.finishAssistantSegment(event.TurnID)
		case transcript.ReasoningDelta:
			m.timeline.appendThinking(event.TurnID, 0, event.Delta)
		case transcript.ToolStarted:
			m.timeline.startToolWithInput(event.TurnID, 0, event.ExecutionID, event.ToolID, event.Name, event.Argument, event.ParentExecutionID, event.ParentToolID, event.Sequence, event.Input)
		case transcript.ToolOutputUpdated:
			m.timeline.updateToolOutput(event.ExecutionID, event.ToolID, event.Output)
		case transcript.ToolFinished:
			m.timeline.finishTool(event.ExecutionID, event.ToolID, "", nil, time.Duration(event.DurationMS)*time.Millisecond, event.Failed, tools.Kinds.UNKNOWN, event.Effect)
		case transcript.DiffAdded:
			m.timeline.addDiff(event.TurnID, event.Path, event.Diff)
		case transcript.PlanUpdated:
			m.timeline.addPlanUpdate(event.TurnID, event.Plan)
		case transcript.TurnFinished:
			m.timeline.endTurn(event.TurnID)
		default:
			panic("unsupported test transcript event")
		}
	}
}

// RestoreCanonicalTranscript projects a canonical thread into a fresh timeline.
func (m *UI) RestoreCanonicalTranscript(thread transcript.Thread) { m.timeline.restoreThread(thread) }

// PendingTranscriptPersistence returns the strongest undrained reducer policy.
func (m *UI) PendingTranscriptPersistence() string {
	return m.timeline.pendingPersist.String()
}

// DrainTranscriptPersistence consumes the current reducer persistence policy.
func (m *UI) DrainTranscriptPersistence() tea.Cmd { return m.transcriptPersistenceCmd() }

// SeedSessionOwnedState seeds non-transcript state for lifecycle behavior tests.
func (m *UI) SeedSessionOwnedState() {
	m.session.WorkingSet.RestoreDiffBodies(map[string]string{"old.go": "change"}, time.Now())
	m.session.Checkpoints.StartTurn("old-turn", 1, time.Now())
	m.session.Plan = code.Plan{Steps: []code.PlanStep{{Text: "old"}}}
	m.session.Run.RestoreUsage(SessionUsageSnapshot{In: 10, Out: 20})
}

// SessionOwnedStateEmpty reports whether fresh-session replacement cleared auxiliary state.
func (m *UI) SessionOwnedStateEmpty() bool {
	return len(m.session.WorkingSet.DiffBodies()) == 0 && len(m.session.Plan.Steps) == 0 && m.session.Run.UsageSnapshot().In == 0 && m.session.Run.UsageSnapshot().Out == 0
}

// ResumeLatestSavedSession resumes the workspace-selected session for behavior tests.
func (m *UI) ResumeLatestSavedSession(ctx context.Context) error { return m.resumeLatestSession(ctx) }

// NewStartupVaultUnlockModelForTest creates the pre-launch vault surface.
func NewStartupVaultUnlockModelForTest(setup, retry bool) tea.Model {
	m := newVaultUnlockModel(setup, retry)
	m.exitOnCancel = true
	return m
}

// NewStartupCancelledForTest creates a launch instance cancelled before application wiring.
func NewStartupCancelledForTest() *Zarlcode { return &Zarlcode{startupCancelled: true} }

// TerminalGraphicsOutput wires the production native-image transport to a caller-owned file.
func (m *UI) TerminalGraphicsOutput(file *os.File) io.Writer { return m.terminalOutput(file) }

// CaptureTerminalGraphicsOutput forces native transport only for terminal-byte capture tests.
func (m *UI) CaptureTerminalGraphicsOutput(file *os.File) io.Writer {
	m.graphics = &terminalGraphics{}
	return terminalGraphicsOutput{File: file, graphics: m.graphics}
}
