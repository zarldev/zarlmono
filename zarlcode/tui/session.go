package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// Session holds the shared mutable state that runner events update and
// multiple panes read. It replaces the 15+ scattered fields on the old UI
// struct, giving each pane a single source of truth for workspace identity,
// run progress, plan state, and user preferences.
//
// The shell owns the Session; panes receive a pointer in Draw so they can
// read live state without holding their own copies. Runner events flow through
// handleRunnerMsg, which delegates state changes to Session mutation methods;
// panes then re-render on the next frame from the updated session.
type Session struct {
	// Workspace identity.
	Workspace    string  // ~-shortened display path
	WorkspaceDir string  // real path for file operations
	Branch       string  // git branch, or ""
	PR           *PRInfo // open GitHub PR for Branch, or nil until resolved

	// Active provider/model display state.
	Provider string
	Model    string
	// meta resolves the active model's per-token cost, provider class, and
	// capabilities from the registry. nil in tests built without settings —
	// the cost basis then stays at its defaults.
	meta modelMeta
	// Provider specs for repoint detection after settings change.
	ProvFallback engine.ProviderSpec // env-derived default
	ProvSpec     engine.ProviderSpec // currently-pointed selection
	// Model list cache — populated by async fetch, read by quick pick and
	// settings dialog. Keyed by provider name.
	ModelCache map[string][]string

	// Persisted session identity.
	StartedAt   time.Time // when this TUI session launched
	ID          string    // persisted session id, empty until first save
	Label       string
	LabelManual bool
	CreatedAt   time.Time

	// Runtime modes and telemetry.
	PlanMode           bool // PLAN mode (shift+tab): read-only tools, planning prompt
	CockpitExpanded    bool // full-width dashboard (ctrl+l)
	StateSidebarHidden bool // temporary shell preference toggled with ctrl+b
	Run                RunState

	// User preferences loaded from the settings store.
	ConfirmQuit bool

	// AutoCompact mirrors the compaction_mode setting: true (default) means the
	// runner auto-compacts; false means manual, so the cockpit warns near the
	// trigger instead. compactWarned latches the one-shot warning so it fires
	// once per crossing rather than every iteration.
	AutoCompact   bool
	compactWarned bool

	// Transient notification — shown at the right of the status bar.
	Toast     string
	ToastTone toastTone
	ToastAt   time.Time

	// Durable-ish per-session working state.

	// Plan is the latest structured plan from update_plan. The plan overlay
	// (ctrl+p) and transcript plan notices read this.
	Plan code.Plan

	// WorkingSet records file mutations observed during this TUI session.
	WorkingSet *WorkingSet

	// Checkpoints records per-turn pre-images for changed files so a later UI can
	// offer rollback without asking the runner to own TUI-shaped state.
	Checkpoints *Checkpoints

	// EventLog holds a ring of the most recent runner events for inspector
	// debugging.
	EventLog *EventRing

	// Event-derived state (populated by runner-event Session methods, read by panes).

	// LastToolResult holds the most recent tool's Result (any) for rich
	// rendering by the timeline pane.
	LastToolResult any

	// LastToolEffects holds the most recent tool's typed Effects, replacing
	// the old firstEffectSummary string flattening.
	LastToolEffects []tools.Effect

	// LastParentToolCallID is the ParentToolCallID from the most recent
	// ConversationStarted/Completed, linking sub-agents to their spawn call.
	LastParentToolCallID string

	// LastAgentName is the AgentName from ConversationStarted.
	LastAgentName string

	// Transactional event state (cleared per-turn).

	// PendingSkillNames tracks skill_load ToolStartedMsg parameters by ToolID
	// so skill names can be surfaced when the tool completes.
	PendingSkillNames map[string]string

	// SkipStartedPrompt suppresses the ConversationStarted user row for a
	// queued input already rendered while the previous turn was live.
	SkipStartedPrompt string
	// SubmittedAttachments carries the human-visible metadata for the next
	// top-level prompt. Provider payload bytes remain on the runner path.
	SubmittedAttachments []attachmentMetadata
}

type toastTone int

const (
	toastInfo toastTone = iota
	toastSuccess
	toastError
	toastWarn
)

// NewSession returns a Session with sensible defaults.
func NewSession(workspace, workspaceDir, branch string) *Session {
	return &Session{
		Workspace:    workspace,
		WorkspaceDir: workspaceDir,
		Branch:       branch,
		StartedAt:    time.Now(),
		AutoCompact:  true,
		WorkingSet:   NewWorkingSet(workspaceDir),
		Checkpoints:  NewCheckpoints(workspaceDir),
		EventLog:     NewEventRing(64),
		ModelCache:   make(map[string][]string),
	}
}

// maybeWarnCompaction raises a one-shot cockpit toast when auto-compaction is
// off and the live context has crossed the compaction trigger, so the user
// knows to compact on demand. The warning latches until pressure falls back
// under the threshold (e.g. after a manual compaction), so it fires once per
// crossing instead of every iteration.
func (s *Session) maybeWarnCompaction() {
	if s.AutoCompact || !s.Run.overPressure() {
		s.compactWarned = false
		return
	}
	if s.compactWarned {
		return
	}
	s.compactWarned = true
	s.SetToastTone(fmt.Sprintf("⚠ context %d%% full — compact to free space", int(s.Run.fillFrac()*100)), toastWarn)
}

// SetToast records a status-bar notification with an expiry timestamp. The tone
// is inferred for existing callers so legacy "✓ ..." / "✗ ..." messages still
// render with semantic colours.
func (s *Session) SetToast(msg string) {
	s.SetToastTone(msg, inferToastTone(msg))
}

func (s *Session) SetSuccessToast(msg string) {
	s.SetToastTone(ensureToastPrefix(msg, "✓"), toastSuccess)
}

func (s *Session) SetErrorToast(msg string) {
	s.SetToastTone(ensureToastPrefix(sanitizeUIError(msg), "✗"), toastError)
}

// sanitizeUIError keeps implementation details out of the user-facing status
// bar. Storage-driver and context machinery are useful in logs, but raw SQL
// and Go cancellation text are neither actionable nor safe to expose in the
// conversation UI.
func sanitizeUIError(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "context deadline exceeded"), strings.Contains(lower, "deadline exceeded"):
		return "request timed out — please try again"
	case strings.Contains(lower, "context canceled"), strings.Contains(lower, "context cancelled"), strings.Contains(lower, "operation canceled"), strings.Contains(lower, "operation cancelled"):
		return "request canceled"
	case strings.Contains(lower, "sqlite"), strings.Contains(lower, "sql:"),
		strings.Contains(lower, "database is locked"), strings.Contains(lower, "database is busy"),
		strings.Contains(lower, "database is closed"), strings.Contains(lower, "constraint failed"),
		strings.Contains(lower, "foreign key constraint"):
		return "session storage unavailable — please try again"
	default:
		return msg
	}
}

func (s *Session) SetToastTone(msg string, tone toastTone) {
	s.Toast = msg
	s.ToastTone = tone
	s.ToastAt = time.Now()
}

func (s *Session) SetCockpitExpanded(expanded bool) {
	s.CockpitExpanded = expanded
}

func (s *Session) TogglePlanMode() bool {
	s.PlanMode = !s.PlanMode
	return s.PlanMode
}

func (s *Session) SetSkipStartedPrompt(prompt string) {
	s.SkipStartedPrompt = prompt
}

func (s *Session) SetSubmittedAttachments(attachments []attachmentMetadata) {
	s.SubmittedAttachments = append([]attachmentMetadata(nil), attachments...)
}

func (s *Session) TakeSubmittedAttachments() []attachmentMetadata {
	attachments := s.SubmittedAttachments
	s.SubmittedAttachments = nil
	return attachments
}

func (s *Session) SetConfirmQuit(confirm bool) {
	s.ConfirmQuit = confirm
}

func (s *Session) SetWorkspace(root, model string) {
	s.Workspace = shortenHome(root)
	s.WorkspaceDir = root
	s.workingSet().SetWorkspaceDir(root)
	s.checkpoints().SetWorkspaceDir(root)
	s.Branch = gitBranch(root)
	s.PR = nil // resolved asynchronously by fetchPRCmd
	s.Model = model
	s.ApplyModelPricing(model)
}

func (s *Session) CacheModels(provider string, models []string) {
	if s.ModelCache == nil {
		s.ModelCache = make(map[string][]string)
	}
	s.ModelCache[provider] = append([]string(nil), models...)
}

func (s *Session) ClearIdentity() {
	s.ID = ""
	s.Label = ""
	s.LabelManual = false
	s.CreatedAt = time.Time{}
}

func (s *Session) SetIdentity(id, label string, labelManual bool, createdAt time.Time) {
	s.ID = id
	s.Label = label
	s.LabelManual = labelManual
	s.CreatedAt = createdAt
}

func (s *Session) EnsureIdentity(id string, now time.Time) {
	if s.ID == "" {
		s.ID = id
		s.CreatedAt = now
	}
}

// resetSession clears conversation-owned runtime and persisted state while
// retaining workspace, provider, model, and user display preferences.
func (s *Session) resetSession() {
	s.ClearIdentity()
	s.Run.clearSession()
	s.Plan = code.Plan{}
	s.WorkingSet = NewWorkingSet(s.WorkspaceDir)
	s.Checkpoints = NewCheckpoints(s.WorkspaceDir)
	s.EventLog = NewEventRing(64)
	s.LastToolResult = nil
	s.LastToolEffects = nil
	s.LastParentToolCallID = ""
	s.LastAgentName = ""
	s.PendingSkillNames = nil
	s.SkipStartedPrompt = ""
	s.SubmittedAttachments = nil
}

func (s *Session) SetProviderContext(fallback, current engine.ProviderSpec) {
	s.ProvFallback = fallback
	s.ProvSpec = current
}

func (s *Session) ProviderContext() (engine.ProviderSpec, engine.ProviderSpec) {
	return s.ProvFallback, s.ProvSpec
}

func (s *Session) ActiveProviderSpec() engine.ProviderSpec {
	return s.ProvSpec
}

func (s *Session) SetActiveProviderSpec(spec engine.ProviderSpec) {
	s.ProvSpec = spec
	s.Provider = spec.Name
	s.Model = spec.Model
}

func (s *Session) SetActiveModel(model string) {
	s.Model = model
	s.ProvSpec.Model = model
}

// modelMeta is the slice of the provider registry the Session needs to
// resolve a model's cost basis and provider class. Satisfied by
// *backends.ProviderRegistry. Defined consumer-side so the cockpit stays
// decoupled from the registry's full surface.
type modelMeta interface {
	// ResolveCostCached returns the per-1k USD (input, output) rate without
	// performing I/O on the Bubble Tea update path.
	ResolveCostCached(provider, model string) (float64, float64, bool)
	IsLocal(provider string) bool
	IsSubscription(provider string) bool
}

// SetModelMeta wires model metadata for cost resolution and pricing display.
func (s *Session) SetModelMeta(m modelMeta) {
	s.meta = m
}

// refreshCostBasis recomputes the cockpit's per-token cost and provider
// class from the live Provider/Model via the registry — the single place
// pricing and local/subscription classing are resolved, replacing the
// duplicated substring price table and name-literal classing.
func (s *Session) refreshCostBasis() {
	if s.meta == nil {
		return
	}
	s.Run.local = s.meta.IsLocal(s.Provider)
	s.Run.subscription = s.meta.IsSubscription(s.Provider)
	if in, out, ok := s.meta.ResolveCostCached(s.Provider, s.Model); ok {
		s.Run.inCostPer1k, s.Run.outCostPer1k = in, out
	} else {
		s.Run.inCostPer1k, s.Run.outCostPer1k = 0, 0
	}
}

func (s *Session) SetProviderDisplay(name string) {
	s.Provider = name
}

func (s *Session) ApplyModelPricing(model string) {
	s.Model = model
}

func (s *Session) SetPricing(inPer1k, outPer1k float64) {
	s.Run.inCostPer1k, s.Run.outCostPer1k = inPer1k, outPer1k
}

func (s *Session) SetContextWindow(tokens int) {
	if tokens > 0 {
		s.Run.window = tokens
	}
}

func (s *Session) SetPressureConfig(window, reserve int) {
	s.Run.pressureWindow = window
	s.Run.pressureReserve = reserve
}

func (s *Session) ApplyProviderCostBasis(spec engine.ProviderSpec) {
	s.Provider = spec.Name
	s.Model = spec.Model
	s.refreshCostBasis()
}

// ToastExpiryCmd returns a command that wakes the Update loop when the
// current toast is due to expire. Returns nil when no toast is active.
func (s *Session) ToastExpiryCmd() tea.Cmd {
	if s.Toast == "" {
		return nil
	}
	return oneShotTimerCmd(mainToastTTL, func(time.Time) tea.Msg { return mainToastMsg{} })
}

func (s *Session) checkpoints() *Checkpoints {
	if s.Checkpoints == nil {
		s.Checkpoints = NewCheckpoints(s.WorkspaceDir)
	}
	return s.Checkpoints
}

func (s *Session) logEvent(kind, detail string) {
	if s.EventLog == nil {
		s.EventLog = NewEventRing(64)
	}
	s.EventLog.Add(EventRingEntry{Kind: kind, Detail: detail, At: time.Now()})
}

func (s *Session) workingSet() *WorkingSet {
	if s.WorkingSet == nil {
		s.WorkingSet = NewWorkingSet(s.WorkspaceDir)
	}
	return s.WorkingSet
}
