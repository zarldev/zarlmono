package tui

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

// beforeTurn transfers a reservation from Update to the persistence FIFO.
// It excludes runtime mutations before capture, throughout the FIFO wait and
// durable commit, until atomic conversion to turn admission or release.
type beforeTurn struct {
	input          rewind.CaptureInput
	expectedActive string
	expectedSource sourceObservation
	sourceWritten  *atomic.Pointer[sourceWrite]
	captureStarted time.Time
	enqueued       time.Time
	queueWait      time.Duration // set by the UI when this row reaches the FIFO head
	previousSave   time.Duration // last successful BEFORE for this session
	saveNanos      atomic.Int64  // published before dispatch or failure delivery
	budgetNanos    atomic.Int64
	attachments    []llm.ContentPart
	reservation    *engine.RuntimeReservation
	swarm          *engine.RecordedSwarmActivation
	swarmOffer     *swarmActivationOffer
	protectExact   bool
	mu             sync.Mutex
	stopping       bool
	admitted       bool
}

// stop excludes future dispatch while the reserved recovery save finishes.
func (b *beforeTurn) stop() {
	b.mu.Lock()
	b.stopping = true
	b.mu.Unlock()
}

func (b *beforeTurn) admit() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopping || b.admitted {
		return false
	}
	b.admitted = true
	return true
}

func (b *beforeTurn) stopped() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stopping
}

// runtimeReservation returns the borrowed recorded-activation reservation when
// this beforeTurn dispatches a swarm activation; otherwise its own reservation.
func (b *beforeTurn) runtimeReservation() *engine.RuntimeReservation {
	if b.swarm != nil {
		return b.swarm.Reservation
	}
	return b.reservation
}

func (m *UI) durableDispatch() bool {
	return m.settings != nil && m.settings.Store != nil && m.liveSink != nil
}

func (m *UI) enqueueBeforeTurn(op liveTurnOperation, prompt string, attachments []llm.ContentPart, queuedID int) tea.Cmd {
	started := time.Now()
	reservation, err := m.modeTargetReservation(prompt, queuedID)
	if err != nil {
		return m.rejectBeforeTurn(op, prompt, attachments, err)
	}
	transferred := false
	defer func() {
		if !transferred {
			reservation.Release()
			if m.liveOperation.promotingExact {
				m.exactResume = false
			}
		}
	}()
	thread := m.timeline.transcriptThread()
	canonical, err := thread.CaptureCheckpoint()
	if err != nil {
		return m.rejectBeforeTurn(op, prompt, attachments, err)
	}
	exact, err := reservation.SupportsExactCheckpoint()
	if err != nil {
		return m.rejectBeforeTurn(op, prompt, attachments, err)
	}
	if !m.exactResume && exact && canonical.Revision() == 0 {
		if m.initialActiveErr != nil {
			return m.rejectBeforeTurn(op, prompt, attachments, m.initialActiveErr)
		}
		// Only a qualified, new conversation can acquire exact protection.
		// Other conversations retain guarded ordinary persistence.
		m.liveOperation.promotingExact = true
		m.exactResume = true
	}
	snapshot, err := m.snapshotBeforeTurn(thread, canonical)
	if err != nil {
		return m.rejectBeforeTurn(op, prompt, attachments, err)
	}
	// Retain the submitted prompt durably until settlement commits.
	// Attachment bytes are retained with the unsubmitted draft and boundary.
	snapshot.record.PendingJSON, err = draft.EncodeWithAttachments(prompt, attachments)
	if err != nil {
		return m.rejectBeforeTurn(op, prompt, attachments, err)
	}
	ctx, cancel := context.WithTimeout(m.appContext(), sessionSaveCommandTTL)
	defer cancel()
	sourceVersion, err := m.observeSource(ctx, op.sessionID)
	if err != nil {
		return m.rejectBeforeTurn(op, prompt, attachments, err)
	}
	before := &beforeTurn{
		captureStarted: started,
		input: rewind.CaptureInput{
			ID: uuid.NewString(), SessionID: op.sessionID, Workspace: m.settings.WorkspaceRoot(),
			Boundary: rewind.Boundary{PromptID: op.promptID, PromptText: prompt, HasAttachments: len(attachments) != 0,
				Attachments:   llm.CloneContentParts(attachments),
				SettledTurnID: m.settledTurnID, EventWatermark: m.settledWatermark, InitialContinuation: m.initialContinuation},
			Transcript: canonical,
		},
		expectedActive: m.initialActive,
		expectedSource: sourceVersion,
		attachments:    llm.CloneContentParts(attachments),
		reservation:    reservation,
		protectExact:   m.liveOperation.promotingExact,
	}
	before.sourceWritten = new(atomic.Pointer[sourceWrite])
	m.liveOperation.source = &sourceObservation{version: sourceVersion.version,
		preceding: append(append([]*atomic.Pointer[sourceWrite](nil), sourceVersion.preceding...), before.sourceWritten)}
	transferred = true
	return m.enqueueSessionPersist(sessionPersistOp{kind: sessionPersistFull, generation: m.transcriptGeneration,
		snapshot: snapshot, before: before, beforeGeneration: op.generation, sourceWritten: before.sourceWritten})
}

func (m *UI) rejectBeforeTurn(op liveTurnOperation, prompt string, attachments []llm.ContentPart, err error) tea.Cmd {
	return func() tea.Msg {
		return settledLiveTurnMsg{sessionID: op.sessionID, generation: op.generation,
			result: beforeTurnFailedMsg{prompt: prompt, attachments: attachments, err: err}}
	}
}

type beforeTurnFailedMsg struct {
	prompt          string
	attachments     []llm.ContentPart
	err             error
	checkpointSaved bool
}

// saveBeforeTurn publishes the guarded recovery row, immutable history and BEFORE
// checkpoint in one transaction. Retained batches are acknowledged only afterward.
func saveBeforeTurn(ctx context.Context, store *db.Store, snapshot *sessionSnapshot, input rewind.CaptureInput, expectedActive string, expectedSource db.SessionContentVersion) (db.SessionContentVersion, error) {
	version, err := snapshot.turnWrite().Before(ctx, store, input, expectedActive, expectedSource)
	if err == nil {
		snapshot.acknowledgeHistory()
	}
	return version, err
}

func (b *beforeTurn) run(ctx, saveCtx context.Context, store *db.Store, snapshot *sessionSnapshot) (tea.Msg, error) {
	reservation := b.runtimeReservation()
	if b.swarm == nil {
		defer reservation.Release()
	}
	started := time.Now()
	err := b.save(saveCtx, store, snapshot)
	b.saveNanos.Store(time.Since(started).Nanoseconds())
	if err != nil {
		return nil, err
	}
	if b.protectExact {
		if err := reservation.ProtectDurableExactContext(); err != nil {
			return beforeTurnFailedMsg{prompt: b.input.Boundary.PromptText, attachments: b.attachments, err: err, checkpointSaved: true}, nil
		}
	}
	input := b.input
	if !b.admit() {
		return beforeTurnFailedMsg{prompt: input.Boundary.PromptText, attachments: b.attachments, err: context.Canceled, checkpointSaved: true}, nil
	}
	ctx = engine.WithToolOutputSession(ctx, input.SessionID)
	if b.swarm != nil {
		result := b.swarm.RunRecorded(ctx, store, input.SessionID)
		if result.Err != nil {
			return beforeTurnFailedMsg{prompt: input.Boundary.PromptText, attachments: b.attachments, err: result.Err, checkpointSaved: true}, nil
		}
		if result.Reason != runner.TerminalCompleted {
			return beforeTurnFailedMsg{prompt: input.Boundary.PromptText, attachments: b.attachments, err: fmt.Errorf("swarm activation ended: %s", result.Reason), checkpointSaved: true}, nil
		}
		return liveTurnFinishedMsg{}, nil
	}
	if snapshot.exact {
		err = reservation.RunRecordedTurn(ctx, input.Boundary.PromptText, b.attachments, store, input.SessionID)
	} else {
		// Canonical exact replay requires the history root established with a
		// BEFORE checkpoint. Ordinary routes retain transcript/context saves
		// and raw tool output without claiming that replay qualification.
		err = reservation.RunTurn(ctx, input.Boundary.PromptText, b.attachments)
	}
	if err != nil {
		return beforeTurnFailedMsg{prompt: input.Boundary.PromptText, attachments: b.attachments, err: err, checkpointSaved: true}, nil
	}
	return liveTurnFinishedMsg{}, nil
}

// save persists the protected input and exact head without admitting a turn.
// Shutdown uses it for a command it claimed before Bubble Tea started execution.
// The caller retains responsibility for releasing the reservation.
func (b *beforeTurn) save(ctx context.Context, store *db.Store, snapshot *sessionSnapshot) error {
	input := b.input
	var err error
	var exact bool
	input.Context, input.Target, exact, err = b.runtimeReservation().PersistenceSnapshot()
	if err == nil && snapshot.exact && !exact {
		err = rewind.ErrTarget
	}
	if err != nil {
		return err
	}
	input.Plan, err = b.runtimeReservation().PlanSnapshot()
	if err != nil {
		return err
	}
	if snapshot.exact {
		snapshot.record.ContextJSON, err = rewind.EncodeResume(snapshot.transcript.Revision, input.Context, input.Target, input.Boundary.SettledTurnID, input.Boundary.EventWatermark, input.Boundary.InitialContinuation)
	} else {
		snapshot.record.ContextJSON, err = encodeSessionJSON(input.Context, "[]")
	}
	if err != nil {
		return err
	}
	snapshot.record.PlanJSON, err = encodePlanJSON(input.Plan)
	if err != nil {
		return err
	}
	snapshot.record.Provider, snapshot.record.Model = input.Target.Provider, input.Target.Model
	budget := snapshot.turnWrite().BeforeBudget(b.previousSave)
	b.budgetNanos.Store(budget.Nanoseconds())
	saveCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	expected := b.expectedSource.expected()
	version, err := saveBeforeTurn(saveCtx, store, snapshot, input, b.expectedActive, expected)
	if err != nil {
		return fmt.Errorf("save BEFORE checkpoint: %w", err)
	}
	b.sourceWritten.Store(&sourceWrite{before: expected, after: version})
	return nil
}

// restoreBeforeInput never overwrites a draft typed while the save was pending.
func (m *UI) restoreBeforeInput(failure beforeTurnFailedMsg) tea.Cmd {
	text := m.composer.text()
	if text != failure.prompt {
		if text != "" {
			text = failure.prompt + "\n\n" + text
		} else {
			text = failure.prompt
		}
		m.composer.setText(text)
	}
	metadata := m.session.TakeSubmittedAttachments()
	for i, part := range failure.attachments {
		attachment := pendingAttachment{Part: part}
		if i < len(metadata) {
			attachment.Metadata = metadata[i]
		}
		m.pendingAttachments = append(m.pendingAttachments, attachment)
	}
	message := failure.err.Error()
	if !failure.checkpointSaved {
		switch {
		case errors.Is(failure.err, sql.ErrTxDone):
			message = "checkpoint commit unconfirmed; check saved state before resending"
		case errors.Is(failure.err, db.ErrSessionWriterWait) && errors.Is(failure.err, context.DeadlineExceeded):
			message = "timed out waiting for the session database; input restored, retry when the writer is free"
		case errors.Is(failure.err, context.DeadlineExceeded):
			message = "checkpoint save timed out; input restored, review and retry"
		}
	}
	m.session.SetErrorToast("turn not dispatched: " + message)
	return tea.Batch(m.toastExpiryCmd(), m.scheduleDraftSave())
}

func (m *UI) addBoundPrompt(text string, attachments []attachmentMetadata) {
	id := ""
	if m.liveOperation != nil {
		id = m.liveOperation.promptID
	}
	change := m.timeline.applyTranscript(transcript.UserSubmitted{EntryID: id, Text: text, Attachments: transcriptAttachments(attachments)})
	m.timeline.appendItem(&userItem{entryID: change.PrimaryEntryID, text: text, attachments: transcriptAttachments(attachments)})
}

func (m *UI) beforeTurnCommand(op sessionPersistOp) tea.Cmd {
	ctx, cancel := context.WithCancel(m.appContext())
	// Recovery persistence has its own bounded lifetime. Cancelling dispatch
	// during shutdown must not discard the submitted recovery prompt.
	saveCtx := context.WithoutCancel(m.appContext())
	m.sessionPersistCurrent.cancel = func() { op.before.stop(); cancel() }
	store, sink := m.settings.Store, m.liveSink
	return func() tea.Msg {
		defer cancel()
		if !op.claimed.CompareAndSwap(false, true) {
			return nil // shutdown owns this command; no sink use after it returns
		}
		result, err := op.before.run(ctx, saveCtx, store, op.snapshot)
		if err != nil {
			result = beforeTurnFailedMsg{prompt: op.before.input.Boundary.PromptText, attachments: op.before.attachments, err: err}
		}
		msg := sessionPersistedMsg{kind: op.kind, generation: op.generation, sessionID: op.sessionID(),
			revision: op.transcriptRevision(), err: err, beforeGeneration: op.beforeGeneration, turnResult: result, operation: op.done}
		// Shutdown must not close dependencies while this command still uses
		// the sink. Its pump remains alive through FlushSessionPersistence.
		if !op.before.stopped() {
			sink.AfterEvents(msg)
		}
		close(op.completed)
		op.done <- msg
		close(op.done)
		if op.before.swarmOffer != nil {
			op.before.swarmOffer.complete()
		}
		return nil
	}
}
