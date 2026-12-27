package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
)

const (
	activeSessionKey      = prefs.KeyActiveSession
	sessionSaveCommandTTL = 2 * time.Second
)

type sessionSaveFailedMsg struct{ Error string }
type sessionClearFailedMsg struct{ Error string }

type sessionSummary struct {
	ID                 string
	Label              string
	LabelManual        bool
	Provider           string
	Model              string
	CreatedAt          time.Time
	SavedAt            time.Time
	Pinned             bool
	PinnedAt           time.Time
	AgentName          string
	ChangedFileCount   int
	PlanCompletedCount int
	PlanTotalCount     int
	HasDraft           bool
	Messages           int
	Workspace          string
}

var errSessionSnapshotEmpty = errors.New("session snapshot empty")

type sessionRestoreDiagnostic string

const (
	sessionRestorePlanCorrupt       sessionRestoreDiagnostic = "plan"
	sessionRestoreDiffBodiesCorrupt sessionRestoreDiagnostic = "diff bodies"
	sessionRestoreUsageCorrupt      sessionRestoreDiagnostic = "usage"
	sessionRestoreDraftCorrupt      sessionRestoreDiagnostic = "draft"
	sessionRestoreHistoryMissing    sessionRestoreDiagnostic = "transcript"
)

type savedSession struct {
	sessionSummary
	Plan               code.Plan
	DiffBodies         map[string]string
	Usage              SessionUsageSnapshot
	Context            []llm.Message
	MCPActivations     engine.MCPActivations
	Transcript         transcript.Thread
	DraftText          string
	DraftAttachments   []llm.ContentPart
	rejectedDraftJSON  []byte
	restoreDiagnostics []sessionRestoreDiagnostic
	settledTurnID      string // explicit exact-head identity; never inferred from transcript shape
	continuation       bool   // validated durable branch provenance, not transcript shape
	exactHead          *rewind.ResumeState
	contentVersion     db.SessionContentVersion
}

func (s *savedSession) addRestoreDiagnostic(diagnostic sessionRestoreDiagnostic) {
	s.restoreDiagnostics = append(s.restoreDiagnostics, diagnostic)
}

func (s *savedSession) consumeRestoreDiagnostics() []sessionRestoreDiagnostic {
	diagnostics := s.restoreDiagnostics
	s.restoreDiagnostics = nil
	return diagnostics
}

func listSavedSessions(ctx context.Context, store *db.Store, wsRoot string) ([]sessionSummary, error) {
	if store == nil {
		return nil, nil
	}
	rows, err := store.ListSessionSummaries(ctx, wsRoot)
	if err != nil {
		return nil, err
	}
	return resumableSessionSummaries(rows), nil
}

func listPickerSessions(ctx context.Context, store *db.Store) ([]sessionSummary, error) {
	if store == nil {
		return nil, nil
	}
	rows, err := store.ListAllSessionSummaries(ctx)
	if err != nil {
		return nil, err
	}
	return resumableSessionSummaries(rows), nil
}

func resumableSessionSummaries(rows []db.SessionRecord) []sessionSummary {
	out := make([]sessionSummary, 0, len(rows))
	for _, r := range rows {
		if r.HasTranscript || r.HasDraft {
			out = append(out, savedSessionSummary(r))
		}
	}
	return out
}

func savedSessionSummary(rec db.SessionRecord) sessionSummary {
	return sessionSummary{
		Workspace:          rec.Workspace,
		ID:                 rec.ID,
		Label:              rec.Label,
		LabelManual:        rec.LabelManual,
		Provider:           rec.Provider,
		Model:              rec.Model,
		CreatedAt:          rec.CreatedAt,
		SavedAt:            rec.UpdatedAt,
		Pinned:             rec.Pinned,
		PinnedAt:           rec.PinnedAt,
		AgentName:          rec.AgentName,
		ChangedFileCount:   rec.ChangedFileCount,
		PlanCompletedCount: rec.PlanCompletedCount,
		PlanTotalCount:     rec.PlanTotalCount,
		HasDraft:           rec.HasDraft,
		Messages:           rec.MessageCount,
	}
}

// exactSessionError retains the representation observed by the original load
// so a later read cannot authorize fallback to an unrelated conversation.
type exactSessionError struct{ cause error }

func (e *exactSessionError) Error() string { return e.cause.Error() }
func (e *exactSessionError) Unwrap() error { return e.cause }

func (m *UI) resumeSession(ctx context.Context, id string) error {
	if m.settings == nil || m.settings.Store == nil {
		return errors.New("session store unavailable")
	}
	saved, err := loadSavedSession(ctx, m.settings.Store, id, m.settings.WorkspaceRoot())
	if err != nil {
		return err
	}
	if saved.exactHead != nil {
		if err := m.resumeExactSession(ctx, saved); err != nil {
			return &exactSessionError{cause: err}
		}
		return nil
	}
	_, err = m.restoreSavedSession(saved, false)
	return err
}

func (m *UI) resumeLatestSession(ctx context.Context) error {
	var activeID string
	var errs []error
	if m.settings != nil && m.settings.Svc != nil {
		if active, err := m.settings.Svc.GetSetting(ctx, prefs.ScopeWorkspace, activeSessionKey); err == nil && active.Value != "" {
			activeID = active.Value
			err := m.resumeSession(ctx, activeID)
			if err == nil {
				return nil
			}
			if stop := m.resumeFailure(ctx, activeID, err); stop != nil {
				return stop
			}
			// A committed continuation must not silently resume its source.
			if _, branchErr := m.settings.Store.GetSessionBranch(ctx, activeID); !errors.Is(branchErr, db.ErrNotFound) {
				return fmt.Errorf("active continuation requires recovery: %w", errors.Join(err, branchErr))
			}
			errs = append(errs, fmt.Errorf("session %q: %w", activeID, err))
		}
	}
	// Only enumerate workspace summaries if the active session was absent or
	// allowed fallback. Each summary is keyed by its unique session ID.
	summaries, err := listSavedSessions(ctx, m.settings.Store, m.settings.WorkspaceRoot())
	if err != nil {
		return err
	}
	for _, summary := range summaries {
		if summary.ID == "" || summary.ID == activeID {
			continue
		}
		err := m.resumeSession(ctx, summary.ID)
		if err == nil {
			return nil
		}
		if stop := m.resumeFailure(ctx, summary.ID, err); stop != nil {
			return stop
		}
		errs = append(errs, fmt.Errorf("session %q: %w", summary.ID, err))
	}
	if len(errs) == 0 {
		return errors.New("no resumable session in this workspace")
	}
	return fmt.Errorf("no valid resumable session in this workspace: %w", errors.Join(errs...))
}

// resumeFailure returns a terminal error for authoritative exact heads or
// uncertain storage. Only a rejected ordinary session permits fallback.
func (m *UI) resumeFailure(ctx context.Context, id string, cause error) error {
	var exactErr *exactSessionError
	if errors.As(cause, &exactErr) || m.rewindRecovery != "" {
		return fmt.Errorf("session %q: %w", id, cause)
	}
	record, err := m.settings.Store.GetSession(ctx, id)
	if (err != nil && !errors.Is(err, db.ErrNotFound)) ||
		(err == nil && strings.HasPrefix(strings.TrimSpace(string(record.ContextJSON)), "{")) {
		return fmt.Errorf("session %q: %w", id, cause)
	}
	return nil
}

func loadSavedSession(ctx context.Context, store *db.Store, id, workspace string) (*savedSession, error) {
	// Retry the whole snapshot, not just its transcript, after concurrent crash
	// recovery. The bound prevents a competing writer from stalling the UI.
	for range 3 {
		saved, err := loadSavedSessionSnapshot(ctx, store, id, workspace)
		if !errors.Is(err, db.ErrTranscriptConflict) && !errors.Is(err, db.ErrCheckpointConflict) {
			return saved, err
		}
	}
	return nil, db.ErrTranscriptConflict
}

func loadSavedSessionSnapshot(ctx context.Context, store *db.Store, id, workspace string) (_ *savedSession, resultErr error) {
	if store == nil {
		return nil, errors.New("session store unavailable")
	}
	state, err := store.GetSessionResumeState(ctx, id)
	if err != nil {
		return nil, err
	}
	prepared, err := engine.PrepareSavedSession(state, id, workspace)
	if err != nil {
		var classified *engine.SavedSessionPreparationError
		if errors.As(err, &classified) && classified.ExactAttempt() {
			return nil, &exactSessionError{cause: err}
		}
		return nil, err
	}
	snapshot := prepared.Snapshot()
	rec := state.Session
	saved := &savedSession{
		sessionSummary: savedSessionSummary(rec),
		Plan:           snapshot.Plan, Context: snapshot.Context, MCPActivations: snapshot.MCPActivations,
		Transcript: snapshot.Transcript, DraftText: snapshot.DraftText, DraftAttachments: snapshot.DraftAttachments,
		rejectedDraftJSON: snapshot.RejectedDraftJSON, continuation: snapshot.Continuation,
		exactHead: snapshot.ExactHead, contentVersion: snapshot.ContentVersion,
	}
	if saved.exactHead != nil {
		saved.settledTurnID = saved.exactHead.SettledTurnID
		defer func() {
			if resultErr != nil {
				resultErr = &exactSessionError{cause: resultErr}
			}
		}()
	}
	if !snapshot.PlanAvailable {
		saved.addRestoreDiagnostic(sessionRestorePlanCorrupt)
	}
	if !snapshot.DraftAvailable {
		saved.addRestoreDiagnostic(sessionRestoreDraftCorrupt)
	}
	if !decodeSessionBlob(rec.DiffBodiesJSON, &saved.DiffBodies) {
		saved.addRestoreDiagnostic(sessionRestoreDiffBodiesCorrupt)
	}
	if !decodeSessionBlob(rec.LastUsageJSON, &saved.Usage) {
		saved.addRestoreDiagnostic(sessionRestoreUsageCorrupt)
	}
	if !snapshot.TranscriptPresent {
		if len(snapshot.Context) != 0 {
			saved.addRestoreDiagnostic(sessionRestoreHistoryMissing)
		}
		return saved, nil
	}
	controls, err := engine.ReadRequestControls(ctx, store, id)
	if err != nil {
		return nil, err
	}
	thread, err := transcript.ReconcileControls(snapshot.Transcript, controls)
	if err != nil {
		return nil, err
	}
	if thread.Revision() > snapshot.StoredRevision {
		saved.contentVersion, err = persistTranscriptRecovery(ctx, store, rec, snapshot.StoredRevision, thread, saved.exactHead, saved.contentVersion)
		if err != nil {
			// A competing write invalidates the entire read snapshot, including
			// context. Never combine it with a newer transcript; retry resume.
			return nil, fmt.Errorf("persist interrupted transcript recovery: %w", err)
		}
	}
	saved.Transcript = thread
	return saved, nil
}

// decodeSessionBlob unmarshals an optional session blob into dst. Empty and
// "null" blobs are absent; malformed blobs are reported to the resume boundary.
func decodeSessionBlob(blob []byte, dst any) bool {
	if len(blob) == 0 || string(blob) == "null" {
		return true
	}
	return json.Unmarshal(blob, dst) == nil
}

// encodeSessionJSON marshals one independently snapshotted session value.
// A serialization error is not equivalent to an empty value and aborts the
// save rather than overwriting a previously valid blob with an empty sentinel.
func encodeSessionJSON(v any, fallback string) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 || string(b) == "null" {
		return []byte(fallback), nil
	}
	return b, nil
}

// encodePlanJSON serialises the session plan, storing "null" when there
// are no steps so an empty plan restores as no overlay.
func encodePlanJSON(p code.Plan) ([]byte, error) {
	if len(p.Steps) == 0 {
		return []byte("null"), nil
	}
	return encodeSessionJSON(p, "null")
}

func (m *UI) ActivateIntro(ctx context.Context) {
	if m.settings == nil {
		m.intro = newIntroPane(m.session.Workspace, nil, "", "")
		return
	}
	sessions, err := listPickerSessions(ctx, m.settings.Store)
	m.intro = newIntroPane(m.settings.WorkspaceRoot(), sessions, m.session.Provider, m.session.Model)
	if err != nil {
		m.intro.err = err.Error()
	}
}

// observeInitialActive captures source-selection ownership, not permission to
// overwrite whichever session happens to be active when a queued save executes.
func (m *UI) observeInitialActive() {
	m.initialActive, m.initialActiveErr = "", nil
	if m.settings == nil || m.settings.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.appContext(), sessionSaveCommandTTL)
	defer cancel()
	m.initialActive, m.initialActiveErr = m.settings.Store.GetSettingExact(ctx, m.settings.WorkspaceRoot(), activeSessionKey)
	if errors.Is(m.initialActiveErr, db.ErrNotFound) {
		m.initialActiveErr = nil
	}
}

func (m *UI) dismissIntroFresh(prompt string) tea.Cmd {
	release, err := m.reserveEmptySession()
	if err != nil {
		m.session.SetErrorToast("start fresh session: " + err.Error())
		return m.toastExpiryCmd()
	}
	m.observeInitialActive()
	m.intro = nil
	m.session.resetSession()
	m.draftGeneration++
	m.composer.setText("")
	m.pendingAttachments = nil
	m.rejectedDraftJSON = nil
	m.transcriptGeneration++
	m.resetTranscriptPersistence()
	m.timeline.Clear()
	m.resetSessionModeTarget(false)
	release()
	prompt = strings.TrimSpace(prompt)
	if route := m.initialModeTarget(); route != nil {
		m.startupPrompt = prompt
		return route
	}
	if prompt == "" {
		return nil
	}
	cmd, accepted := m.acceptSubmit(prompt)
	if !accepted {
		return cmd
	}
	return tea.Batch(cmd, m.clearDraftCmd())
}

func (m *UI) copyIntroSession(source sessionSummary) tea.Cmd {
	if m.live == nil || m.liveOperation != nil || m.manualCompaction != nil || m.sessionRetry != nil || m.sessionPersistRunning || len(m.sessionPersistQueue) != 0 {
		m.intro.err = "session runtime is not ready"
		return nil
	}
	reservation, err := m.live.ReserveRuntime()
	if err != nil {
		m.intro.err = err.Error()
		return nil
	}
	defer reservation.Release()
	ctx, cancel := context.WithTimeout(m.appContext(), sessionSaveCommandTTL)
	defer cancel()
	copied, err := reservation.CopySessionHere(ctx, m.settings, source.ID, source.Workspace)
	if err != nil {
		m.intro.err = "copy session: " + err.Error()
		return nil
	}
	m.publishOrdinarySession(&savedSession{
		sessionSummary: sessionSummary{ID: copied.ID, Label: copied.Label, LabelManual: copied.LabelManual, CreatedAt: copied.CreatedAt},
		Transcript:     copied.Transcript, DraftText: copied.DraftText, DraftAttachments: copied.DraftAttachments,
		contentVersion: copied.ContentVersion,
	})
	m.session.SetSuccessToast("Copied conversation here. Files and plans were not copied.")
	return m.toastExpiryCmd()
}

func (m *UI) resumeIntroSession(id string) tea.Cmd {
	if m.settings == nil {
		return nil
	}
	s, err := loadSavedSession(m.appContext(), m.settings.Store, id, m.settings.WorkspaceRoot())
	if err != nil {
		if errors.Is(err, transcript.ErrCheckpointUnsettled) {
			if inspectErr := m.OpenSavedSessionInspection(m.appContext(), id); inspectErr == nil {
				return nil
			}
		}
		if m.intro != nil {
			m.intro.err = err.Error()
		}
		return nil
	}
	if s.Workspace != m.settings.WorkspaceRoot() {
		if m.intro != nil {
			m.intro.err = fmt.Sprintf("session belongs to workspace %q", s.Workspace)
		}
		return nil
	}
	if m.resumeTargetDiffers(s) {
		m.overlay.push(newResumeTargetDialog(s, m.session.Provider, m.session.Model))
		return nil
	}
	return m.completeResumeSession(s, false)
}

func (m *UI) resumeTargetDiffers(s *savedSession) bool {
	if s == nil || s.Provider == "" || s.Model == "" {
		return false
	}
	active := m.session.ActiveProviderSpec()
	return s.Provider != active.Name || s.Model != active.Model
}

func (m *UI) completeResumeSession(s *savedSession, useSavedTarget bool) tea.Cmd {
	if s == nil {
		return nil
	}
	cmd, err := m.restoreSavedSession(s, useSavedTarget)
	if err != nil {
		m.session.SetErrorToast(err.Error())
		return m.toastExpiryCmd()
	}
	return cmd
}

func (m *UI) restoreSavedSession(s *savedSession, useSavedTarget bool) (tea.Cmd, error) {
	if s.exactHead != nil {
		if err := m.resumeExactSession(m.appContext(), s); err != nil {
			return nil, fmt.Errorf("resume continuation: %w", err)
		}
		return m.toastExpiryCmd(), nil
	}
	if m.manualCompaction != nil || m.liveOperation != nil || m.sessionRetry != nil {
		return nil, fmt.Errorf("wait for the current turn to settle before switching sessions: %w", engine.ErrRuntimeBusy)
	}
	useSavedTarget = useSavedTarget && s.Provider != "" && s.Model != ""
	var prepared engine.TargetUpdate
	if useSavedTarget {
		var err error
		prepared, err = m.prepareOrdinarySessionTarget(s)
		if err != nil {
			return nil, fmt.Errorf("provider switch failed: %w", err)
		}
	}
	if m.live != nil {
		reservation, err := m.live.ReserveRuntime()
		if err != nil {
			return nil, fmt.Errorf("resume session: %w", err)
		}
		if err := reservation.RestoreStoredSession(m.appContext(), engine.StoredSessionRestore{ID: s.ID, Context: s.Context, MCPActivations: s.MCPActivations, Target: prepared, UseSavedTarget: useSavedTarget}, m.settings.Svc); err != nil {
			reservation.Release()
			return nil, fmt.Errorf("resume session: %w", err)
		}
		defer reservation.Release()
	} else if err := m.settings.Svc.SetSetting(m.appContext(), prefs.ScopeWorkspace, activeSessionKey, s.ID); err != nil {
		return nil, fmt.Errorf("select saved session: %w", err)
	}
	m.publishOrdinarySession(s)
	noticeLabel := introSessionDisplayLabel(s.sessionSummary)
	notice := fmt.Sprintf("resumed session %q — %d message(s)", noticeLabel, s.Messages)
	if !s.SavedAt.IsZero() {
		notice += ", saved " + formatAgo(time.Since(s.SavedAt))
	}
	diagnostics := s.consumeRestoreDiagnostics()
	if len(diagnostics) > 0 {
		slog.WarnContext(m.appContext(), "resume session with incomplete saved details", "session", s.ID, "details", diagnostics)
		if slices.Contains(diagnostics, sessionRestoreHistoryMissing) {
			notice = "Model context restored without visible history; " + notice
		}
		if len(diagnostics) > 1 || diagnostics[0] != sessionRestoreHistoryMissing {
			notice += "; some saved details were unavailable"
		}
		m.session.SetToastTone(notice, toastWarn)
	} else {
		m.session.SetSuccessToast(notice)
	}
	if useSavedTarget {
		m.markManualTargetOverride()
		m.session.SetActiveProviderSpec(prepared.Spec)
		m.session.ApplyProviderCostBasis(prepared.Spec)
		m.appliedReasoning, m.appliedWindow = activeProviderPolicy(m.settings, prepared.Spec.Name)
		if prepared.Window > 0 {
			m.session.SetContextWindow(prepared.Window)
			m.SetPressureConfig(prepared.Window, m.session.Run.pressureReserve)
		}
		if m.settings.Registry != nil {
			m.settings.Registry.SetActiveName(prepared.Spec.Name)
		}
	}
	return m.toastExpiryCmd(), nil
}

func (m *UI) publishOrdinarySession(s *savedSession) {
	m.intro = nil
	m.resetSessionModeTarget(true)
	m.session.resetSession()
	m.draftGeneration++
	m.transcriptGeneration++
	m.resetTranscriptPersistence()
	m.sourceBaseline = s.contentVersion
	m.pendingAttachments = nil
	for _, part := range llm.CloneContentParts(s.DraftAttachments) {
		m.pendingAttachments = append(m.pendingAttachments, restoredAttachment(part))
	}
	m.session.SetIdentity(s.ID, s.Label, s.LabelManual, s.CreatedAt)
	m.initialActive, m.initialActiveErr = s.ID, nil
	m.timeline.restoreThread(s.Transcript)
	m.transcriptPersisted = s.Transcript.Revision()
	m.transcriptPersistedSessionID = s.ID
	m.settledTurnID = s.settledTurnID
	m.rejectedDraftJSON = append(m.rejectedDraftJSON[:0], s.rejectedDraftJSON...)
	m.composer.setText(s.DraftText)
	m.durableDraftText = s.DraftText
	m.resetInputHistoryBrowse()
	// Rehydrate the per-session working state so the plan overlay, Files
	// dock + diff viewer, and cockpit totals reflect the resumed session.
	m.session.Plan = s.Plan
	m.session.workingSet().RestoreDiffBodies(s.DiffBodies, s.SavedAt)
	m.session.Run.RestoreUsage(s.Usage)
}

type sessionSnapshot struct {
	record         db.SessionRecord
	transcript     db.TranscriptUpdate
	allEntries     []db.TranscriptEntry
	exact          bool
	history        *engine.LiveRunner       // borrowed until the full-save FIFO drains
	historyBatches []db.SessionHistoryBatch // owned immutable retry snapshot
	accounting     db.SessionAccountingBatch
}

func (m *UI) sessionSnapshot() (*sessionSnapshot, error) {
	if m.unsavedTurnError != nil {
		return nil, m.unsavedTurnError // only a newly settled turn may advance the exact head
	}
	if m.settings == nil || m.settings.Store == nil || m.live == nil {
		return nil, errSessionSnapshotEmpty
	}
	contextCache := m.live.ContextSnapshot()
	if len(contextCache) == 0 || m.timeline.transcriptThread().IsEmpty() {
		return nil, errSessionSnapshotEmpty
	}
	return m.sessionSnapshotWithContext(contextCache)
}

// sessionSnapshotWithContext also supports the initial empty BEFORE boundary.
// Normal shutdown/full saves retain sessionSnapshot's nonempty requirement.
func (m *UI) sessionSnapshotWithContext(contextCache []llm.Message) (*sessionSnapshot, error) {
	return m.sessionSnapshotForBoundary(contextCache, m.settledTurnID, m.settledWatermark, m.initialContinuation)
}

func (m *UI) sessionSnapshotForBoundary(contextCache []llm.Message, turnID string, watermark uint64, initial rewind.InitialContinuation) (*sessionSnapshot, error) {
	return m.captureSessionSnapshot(m.timeline.transcriptThread(), contextCache, turnID, watermark, initial, nil)
}

func (m *UI) snapshotBeforeTurn(thread transcript.Thread, canonical transcript.Checkpoint) (*sessionSnapshot, error) {
	return m.captureSessionSnapshot(thread, nil, m.settledTurnID, m.settledWatermark, m.initialContinuation, &canonical)
}

func (m *UI) captureSessionSnapshot(thread transcript.Thread, contextCache []llm.Message, turnID string, watermark uint64, initial rewind.InitialContinuation, before *transcript.Checkpoint) (*sessionSnapshot, error) {
	if m.settings == nil || m.settings.Store == nil || m.live == nil {
		return nil, errSessionSnapshotEmpty
	}
	m.session.EnsureIdentity(uuid.NewString(), time.Now())
	if contextCache == nil {
		contextCache = []llm.Message{}
	}

	expected := m.persistedTranscriptRevision(m.session.ID)
	target := m.live.RunTarget()
	var contextJSON []byte
	var err error
	var records []transcript.Record
	switch {
	case before != nil:
		// The FIFO can only advance the persisted revision. An already
		// durable thread needs no update rows. PrepareHistory still owns
		// the full checkpoint for independent validation and publication.
		if before.Revision() != expected {
			records, err = before.Records()
		}
	case m.exactResume:
		checkpoint, captureErr := thread.CaptureCheckpoint()
		if captureErr != nil {
			return nil, fmt.Errorf("%w: %w", rewind.ErrInvalid, captureErr)
		}
		if _, err := checkpoint.Restore(); err != nil {
			return nil, err
		}
		records, err = checkpoint.Records()
	default:
		records, err = thread.RecordsSince(0)
	}
	if err != nil {
		return nil, err
	}
	if m.exactResume {
		contextJSON, err = rewind.EncodeResume(thread.Revision(), contextCache, rewindTarget(target), turnID, watermark, initial)
	} else {
		contextJSON, err = rewind.EncodeLegacyContext(contextCache)
	}
	if err != nil {
		return nil, fmt.Errorf("encode context cache: %w", err)
	}
	activationsJSON, err := m.live.MCPActivations().Encode()
	if err != nil {
		return nil, fmt.Errorf("encode MCP selections: %w", err)
	}
	usageJSON, err := encodeSessionJSON(m.session.Run.UsageSnapshot(), "null")
	if err != nil {
		return nil, fmt.Errorf("encode usage: %w", err)
	}
	diffBodiesJSON, err := encodeSessionJSON(m.session.WorkingSet.DiffBodies(), "{}")
	if err != nil {
		return nil, fmt.Errorf("encode diff bodies: %w", err)
	}
	planJSON, err := encodePlanJSON(m.session.Plan)
	if err != nil {
		return nil, fmt.Errorf("encode plan: %w", err)
	}
	pendingJSON, err := draft.EncodeWithAttachments(m.composer.text(), m.attachmentParts())
	if err != nil {
		return nil, fmt.Errorf("encode draft: %w", err)
	}
	if m.composer.text() == "" && len(m.rejectedDraftJSON) != 0 {
		pendingJSON = append([]byte(nil), m.rejectedDraftJSON...)
	}
	changedFileCount := len(m.session.WorkingSet.FilesChangedThisSession())
	planCompletedCount := 0
	for _, step := range m.session.Plan.Steps {
		if step.Status == code.StepStatuses.COMPLETED {
			planCompletedCount++
		}
	}

	messageCount := thread.MessageCount()
	provider, model := m.session.Provider, m.session.Model
	if m.exactResume {
		provider, model = target.Spec.Name, target.Model
	}
	transcriptUpdate, allEntries := m.transcriptUpdateFromRecords(thread, records, expected)
	history, accounting, err := m.live.RecordedHistoryWithAccountingBatch(m.session.ID)
	if err != nil {
		return nil, err
	}
	return &sessionSnapshot{record: db.SessionRecord{
		ID:                 m.session.ID,
		Workspace:          m.settings.WorkspaceRoot(),
		Label:              m.session.Label,
		LabelManual:        m.session.LabelManual,
		Provider:           provider,
		Model:              model,
		ContextJSON:        contextJSON,
		PendingJSON:        pendingJSON,
		LastUsageJSON:      usageJSON,
		MCPActivationsJSON: activationsJSON,
		DiffBodiesJSON:     diffBodiesJSON,
		PlanJSON:           planJSON,
		ChangedFileCount:   changedFileCount,
		PlanCompletedCount: planCompletedCount,
		PlanTotalCount:     len(m.session.Plan.Steps),
		MessageCount:       messageCount,
		CreatedAt:          m.session.CreatedAt,
	}, transcript: transcriptUpdate, allEntries: allEntries, exact: m.exactResume, history: m.live,
		historyBatches: history, accounting: accounting}, nil
}

func (s *sessionSnapshot) acknowledgeHistory() {
	if s.history != nil {
		s.history.AcknowledgeRecordedHistoryWithAccountingBatch(s.record.ID, s.historyBatches, s.accounting)
	}
}

func (s *sessionSnapshot) commitGuarded(ctx context.Context, store *db.Store, expected db.SessionContentVersion) error {
	if err := store.CommitCheckpointTurnWithAccountingBatch(ctx, s.record, s.transcript, expected, s.accounting, s.historyBatches...); err != nil {
		return err
	}
	s.acknowledgeHistory()
	return nil
}

func saveSessionSnapshot(ctx context.Context, settings *engine.Settings, snapshot *sessionSnapshot) error {
	if settings == nil || settings.Store == nil || snapshot == nil {
		return nil
	}
	if err := settings.Store.CommitCompletedTurnWithAccountingBatch(ctx, snapshot.record, snapshot.transcript, snapshot.accounting, snapshot.historyBatches...); err != nil {
		return fmt.Errorf("save session snapshot: %w", err)
	}
	snapshot.acknowledgeHistory()
	return nil
}

func (m *UI) SaveSession(ctx context.Context) error {
	return m.saveSession(ctx, false)
}

// A final save owns the drained FIFO. Persist even a draft without a transcript
// against the last acknowledged version, never the canceled application context.
func (m *UI) saveSession(ctx context.Context, final bool) error {
	if m.sourceConflict {
		return fmt.Errorf("%s: %w", sourceConflictNotice, db.ErrCheckpointConflict)
	}
	if m.manualCompaction != nil {
		return engine.ErrRuntimeBusy
	}
	if m.liveOperation != nil && (m.exactResume || m.durableDispatch()) {
		return nil // retain the last paired head until durable settlement
	}
	if m.rewindRecovery != "" {
		return errors.New("restart to recover committed continuation before saving")
	}
	snapshot, err := m.sessionSnapshot()
	var op sessionPersistOp
	switch {
	case errors.Is(err, errSessionSnapshotEmpty):
		if !final || m.settings == nil || m.settings.Store == nil || m.intro != nil || !m.canPersistDraft() ||
			(m.composer.text() == "" && len(m.pendingAttachments) == 0 && len(m.rejectedDraftJSON) != 0) {
			return nil
		}
		op, err = m.draftPersistOp(m.draftGeneration)
		if err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		op = sessionPersistOp{kind: sessionPersistFull, snapshot: snapshot, guarded: snapshot.exact}
	}
	op.sourceObserved = sourceObservation{version: m.sourceBaseline}
	op.sourceWritten = new(atomic.Pointer[sourceWrite])
	if err := executeVersionedSessionPersist(ctx, m.settings.Store, &op); err != nil {
		if errors.Is(err, db.ErrCheckpointConflict) {
			m.sourceConflict = true
		}
		return err
	}
	m.acknowledgeSource(&op)
	m.acknowledgeDurableDraft(&op)
	if snapshot != nil {
		m.transcriptPersistedSessionID, m.transcriptPersisted = snapshot.record.ID, snapshot.transcript.Revision
	}
	return nil
}

// sessionDeletionPending identifies a barrier that forbids final shutdown saves
// for the active identity, without suppressing saves when an older identity retires.
func (m *UI) sessionDeletionPending() bool {
	if op := m.sessionPersistCurrent; op != nil && op.kind == sessionPersistDelete && op.sessionID() == m.session.ID {
		return true
	}
	for _, op := range m.sessionPersistQueue {
		if op.kind == sessionPersistDelete && op.sessionID() == m.session.ID {
			return true
		}
	}
	return false
}

// CloseSessionPersistence makes the final flush before the application closes
// the runner. A joined manual save that still fails has no remaining retry
// owner. Release its reservation without acknowledging the failed write.
// On timeout, keep ownership and call again before closing dependencies.
func (m *UI) CloseSessionPersistence(ctx context.Context) error {
	err := m.flushOnExit(ctx)
	if op := m.manualCompaction; op != nil && op.saveErr != nil && ctx.Err() == nil {
		m.releaseManual(op)
	}
	return err
}

// flushOnExit runs only after the UI stops. A failed first attempt must keep
// the original manual retry snapshot and reservation for the lifecycle closer.
func (m *UI) flushOnExit(ctx context.Context) error {
	if m.persistenceClosed {
		return nil
	}
	err := m.FlushSessionPersistence(ctx)
	m.persistenceClosed = err == nil
	return err
}

// FlushSessionPersistence completes queued writes in FIFO order, then writes
// the final resumable snapshot. It is called after the Bubble Tea loop stops,
// when no command can concurrently mutate the queue.
func (m *UI) FlushSessionPersistence(ctx context.Context) (result error) {
	// Cancel inspection immediately, but spend the shutdown budget on durable
	// writes before joining advisory UI work. Retain join ownership on timeout.
	m.inspectionClosed = true
	if op := m.inspectionOperation; op != nil {
		op.stop()
	}
	defer func() { result = errors.Join(result, m.closeInspection(ctx)) }()
	if err := m.joinManual(ctx); err != nil {
		return fmt.Errorf("settle manual compaction: %w", err)
	}
	return m.drainSessionPersistence(ctx)
}

func (m *UI) drainSessionPersistence(ctx context.Context) error {
	var firstErr error
	// A recorded swarm activation must not block its worker past shutdown.
	m.resolveSwarmSettle(m.liveOperation, errSwarmShutdown)
	owner := m.foreground
	if owner != nil && !owner.stopping {
		m.stopForegroundSwarm()
	}
	protectedInput := m.sessionPersistCurrent != nil && m.sessionPersistCurrent.before != nil
	deletingSession := m.sessionDeletionPending()
	// A timed-out flush retains queued reservation ownership for the lifecycle
	// closer's subsequent join; dependencies must remain open until then.
	for _, op := range m.sessionPersistQueue {
		if op.before != nil {
			op.before.stop()
		}
	}
	if m.sessionPersistRunning && m.sessionPersistCurrent != nil {
		if m.sessionPersistCurrent.cancel != nil {
			m.sessionPersistCurrent.cancel()
		}
		current := m.sessionPersistCurrent
		if current.before != nil {
			protectedInput = true
		}
		if current.claimed.CompareAndSwap(false, true) {
			// Bubble Tea may never start a returned command after it stops. Take
			// ownership synchronously; its late closure becomes a no-op.
			err := m.flushUnstartedSessionPersist(ctx, current)
			close(current.completed)
			current.done <- sessionPersistedMsg{sessionID: current.sessionID(), revision: current.transcriptRevision(), err: err}
			close(current.done)
			if current.before != nil && current.before.swarmOffer != nil {
				current.before.swarmOffer.complete()
			}
		}
		select {
		case result := <-m.sessionPersistCurrent.done:
			firstErr = m.acceptShutdownReceipt(current, result)
			if current.retry != nil {
				m.finishSessionRetry(current, result)
			}
			m.sessionPersistRunning = false
			if current.before != nil && current.before.swarmOffer != nil {
				current.before.swarmOffer.complete()
			}
			m.sessionPersistCurrent = nil
			if current.manual != nil {
				if result.err != nil {
					m.finishManualPersist(current.manual, result.err)
					return firstErr
				}
				m.releaseManual(current.manual)
				if current.manual.draftGeneration != m.draftGeneration {
					// The application context may be canceled. Persist any newer
					// draft from the just-acknowledged head using the drain context.
					return m.saveSession(ctx, true)
				}
				return firstErr
			}
		case <-ctx.Done():
			return fmt.Errorf("flush in-flight persistence: %w", ctx.Err())
		}
	}
	for len(m.sessionPersistQueue) != 0 {
		if err := ctx.Err(); err != nil {
			return errors.Join(firstErr, err)
		}
		op := m.sessionPersistQueue[0]
		m.sessionPersistQueue = m.sessionPersistQueue[1:]
		if (op.kind == sessionPersistTranscript || op.kind == sessionPersistFull) && op.sessionID() == m.transcriptPersistedSessionID {
			op.rebaseTranscript(m.transcriptPersisted)
			if op.kind == sessionPersistTranscript && op.transcriptRevision() <= m.transcriptPersisted {
				continue
			}
		}
		if op.before != nil {
			protectedInput = true
		}
		err := m.flushUnstartedSessionPersist(ctx, &op)
		if op.before != nil && op.before.swarmOffer != nil {
			op.before.swarmOffer.complete()
		}
		if err != nil {
			if op.sessionID() == m.session.ID && errors.Is(err, db.ErrCheckpointConflict) {
				m.sourceConflict = true
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("flush queued persistence: %w", err)
			}
		} else if revision := op.transcriptRevision(); op.sessionID() == m.session.ID {
			m.acknowledgeSource(&op)
			m.acknowledgeDurableDraft(&op)
			m.transcriptPersistedSessionID = op.sessionID()
			if revision > m.transcriptPersisted {
				m.transcriptPersisted = revision
			}
		}
		if op.retry != nil {
			m.finishSessionRetry(&op, sessionPersistedMsg{err: err})
		}
	}
	m.sessionPersistQueue = nil
	if owner != nil {
		select {
		case <-owner.stopped:
		case <-ctx.Done():
			return errors.Join(firstErr, ctx.Err())
		}
	}
	if op := m.liveOperation; op != nil && op.interrupted && !deletingSession {
		// Never reconstruct the transcript from partially applied UI events or
		// re-dispatch input. Only receipt-backed evidence can be saved here.
		if m.sourceConflict || op.sessionID != m.session.ID {
			return errors.Join(firstErr, db.ErrCheckpointConflict)
		}
		if err := m.live.SaveInterruptedAccounting(ctx, m.settings.Store, op.sessionID, m.sourceBaseline); err != nil {
			return errors.Join(firstErr, err)
		}
		if m.liveSink.RootAwaitingTerminal() {
			return errors.Join(firstErr, errLiveTerminalMissing)
		}
		op.interrupted = false
		return firstErr
	}
	if protectedInput || deletingSession {
		return firstErr // preserve recovery input and deletion barriers
	}
	// A successful retry advanced the trusted receipt and completed boundary.
	// Save any composer edits made after its capture; a failed retry still
	// blocks sessionSnapshot through unsavedTurnError.
	finalErr := m.saveSession(ctx, true)
	if firstErr != nil && finalErr != nil {
		return errors.Join(firstErr, finalErr)
	}
	if finalErr != nil {
		return finalErr
	}
	return firstErr
}

// acceptShutdownReceipt joins persistence without applying any runner events.
// Only a recorded turn admitted after BEFORE can have new accounting to save.
func (m *UI) acceptShutdownReceipt(current *sessionPersistOp, result sessionPersistedMsg) error {
	if result.err != nil {
		if result.sessionID == m.session.ID && errors.Is(result.err, db.ErrCheckpointConflict) {
			m.sourceConflict = true
		}
		return fmt.Errorf("flush in-flight persistence: %w", result.err)
	}
	if result.sessionID != m.session.ID {
		return nil
	}
	m.acknowledgeSource(current)
	m.acknowledgeDurableDraft(current)
	m.transcriptPersistedSessionID = result.sessionID
	m.transcriptPersisted = max(m.transcriptPersisted, result.revision)
	if current.before != nil && current.before.admitted && current.snapshot.exact {
		op := m.liveOperation
		if op == nil || !op.boundary().Matches(m.session.ID, result.sessionID, current.beforeGeneration) {
			return db.ErrCheckpointConflict
		}
		op.interrupted = true
	}
	return nil
}

// flushUnstartedSessionPersist runs only after shutdown has sole ownership of
// an unstarted operation. BEFORE work saves recovery state but never dispatches.
func (m *UI) flushUnstartedSessionPersist(ctx context.Context, op *sessionPersistOp) error {
	if m.sourceConflict && op.sessionID() == m.session.ID {
		if op.before != nil && op.before.swarm == nil {
			op.before.reservation.Release()
		}
		return db.ErrCheckpointConflict
	}
	if op.before != nil {
		if op.before.swarm == nil {
			defer op.before.reservation.Release()
		}
		return op.before.save(ctx, m.settings.Store, op.snapshot)
	}
	err := executeSessionPersist(ctx, m.settings, op)
	if err != nil && (op.kind == sessionPersistTranscript || op.kind == sessionPersistFull) {
		err = retrySessionTranscriptPersist(ctx, m.settings, op, err)
	}
	return err
}

func (m *UI) saveSessionCmd() tea.Cmd {
	if m.manualCompaction != nil || m.unsavedTurnError != nil || (m.liveOperation != nil && (m.exactResume || m.durableDispatch())) {
		return nil
	}
	snapshot, err := m.sessionSnapshot()
	if errors.Is(err, errSessionSnapshotEmpty) {
		return nil
	}
	if err != nil {
		return func() tea.Msg { return sessionSaveFailedMsg{Error: err.Error()} }
	}
	return m.enqueueSessionPersist(sessionPersistOp{kind: sessionPersistFull, generation: m.transcriptGeneration, snapshot: snapshot})
}

func (m *UI) clearContextAndTimeline() tea.Cmd {
	if m.sessionPersistRunning || len(m.sessionPersistQueue) != 0 {
		m.session.SetErrorToast("wait for session persistence before clearing")
		return m.toastExpiryCmd()
	}
	if m.manualCompaction != nil || m.session.Run.Running || m.liveOperation != nil || m.sessionRetry != nil {
		m.session.SetErrorToast("stop current turn before clearing")
		return m.toastExpiryCmd()
	}
	if m.sourceConflict {
		m.session.SetErrorToast(sourceConflictNotice)
		return nil // never delete the competing source as conflict recovery
	}
	release, err := m.reserveEmptySession()
	if err != nil {
		m.session.SetErrorToast("clear session: " + err.Error())
		return m.toastExpiryCmd()
	}
	defer release()
	oldID := m.session.ID
	ctx, cancel := context.WithTimeout(m.appContext(), sessionSaveCommandTTL)
	defer cancel()
	source, sourceErr := m.observeSource(ctx, oldID)
	m.observeInitialActive()
	if m.initialActive == oldID {
		// The preceding FIFO deletion removes our active pointer. A foreign
		// pointer still fails the subsequent initial checkpoint's comparison.
		m.initialActive = ""
	}
	m.startupPrompt = ""
	m.startupAttachments = nil
	m.startupAttachmentMetadata = nil
	m.session.SetSubmittedAttachments(nil)
	m.draftGeneration++
	m.composer.setText("")
	m.pendingAttachments = nil
	m.rejectedDraftJSON = nil
	m.transcriptGeneration++
	m.resetTranscriptPersistence()
	m.timeline.Clear()
	m.resetSessionModeTarget(false)
	m.session.resetSession()
	m.scheduledModeTargetCmd = m.initialModeTarget()
	m.session.SetSuccessToast("conversation cleared")
	return tea.Batch(m.toastExpiryCmd(), m.enqueueSessionPersist(sessionPersistOp{kind: sessionPersistDelete,
		generation: m.transcriptGeneration, oldID: oldID, sourceObserved: source, sourceErr: sourceErr, guarded: true}))
}

func formatAgo(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

type transcriptSnapshot struct {
	update     db.TranscriptUpdate
	allEntries []db.TranscriptEntry
}

func (m *UI) transcriptSnapshot() (*transcriptSnapshot, error) {
	if m.settings == nil || m.settings.Store == nil || m.timeline.transcriptThread().IsEmpty() {
		return nil, db.ErrNotFound
	}
	m.session.EnsureIdentity(uuid.NewString(), time.Now())
	thread := m.timeline.transcriptThread()
	update, allEntries, err := m.transcriptUpdate(thread, m.persistedTranscriptRevision(m.session.ID))
	if err != nil {
		return nil, err
	}
	return &transcriptSnapshot{update: update, allEntries: allEntries}, nil
}

func saveTranscriptSnapshot(ctx context.Context, store *db.Store, snapshot *transcriptSnapshot) error {
	if snapshot == nil {
		return nil
	}
	return store.UpdateActiveTranscript(ctx, snapshot.update)
}

func (m *UI) transcriptUpdate(thread transcript.Thread, expected uint64) (db.TranscriptUpdate, []db.TranscriptEntry, error) {
	records, err := thread.RecordsSince(0)
	if err != nil {
		return db.TranscriptUpdate{}, nil, err
	}
	update, entries := m.transcriptUpdateFromRecords(thread, records, expected)
	return update, entries, nil
}

func (m *UI) transcriptUpdateFromRecords(thread transcript.Thread, records []transcript.Record, expected uint64) (db.TranscriptUpdate, []db.TranscriptEntry) {
	entries := make([]db.TranscriptEntry, len(records))
	for i, record := range records {
		entries[i] = db.TranscriptEntry{
			Sequence: record.Sequence, EntryID: record.ID, ParentID: record.ParentID,
			TurnID: record.TurnID, Kind: record.Kind, PayloadJSON: record.Payload, Revision: record.Revision,
		}
	}
	update := db.TranscriptUpdate{
		SessionID: m.session.ID, Workspace: m.settings.WorkspaceRoot(), Label: m.session.Label,
		LabelManual: m.session.LabelManual, AgentName: m.session.LastAgentName,
		Provider: m.session.Provider, Model: m.session.Model, MessageCount: thread.MessageCount(),
		CreatedAt: m.session.CreatedAt, Revision: thread.Revision(), Entries: entries,
	}
	rebaseTranscriptUpdate(&update, entries, expected)
	return update, entries
}

func rebaseTranscriptUpdate(update *db.TranscriptUpdate, allEntries []db.TranscriptEntry, revision uint64) {
	update.ExpectedRevision = revision
	if revision == update.Revision {
		update.Entries = nil
		return
	}
	entries := make([]db.TranscriptEntry, 0, len(allEntries))
	for _, entry := range allEntries {
		if entry.Revision > revision {
			entries = append(entries, entry)
		}
	}
	update.Entries = entries
	if len(entries) == 0 {
		update.Revision = revision
	}
}

func transcriptRecoveryUpdate(record db.SessionRecord, expected uint64, thread transcript.Thread) (db.TranscriptUpdate, error) {
	return engine.TranscriptUpdate(record, expected, thread)
}

func (s *sessionSnapshot) turnWrite() engine.TurnWrite {
	return engine.TurnWrite{Record: s.record, Transcript: s.transcript, Exact: s.exact, History: s.historyBatches, Accounting: s.accounting}
}
