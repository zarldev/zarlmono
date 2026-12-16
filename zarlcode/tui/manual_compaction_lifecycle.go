package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/db"
)

// The UI owns admission through the matching full-save receipt. The command
// owns settlement and err until done closes; shutdown can claim it first.
type manualCompaction struct {
	sessionID   string
	reservation *engine.RuntimeReservation
	cancel      context.CancelFunc
	claimed     atomic.Bool
	done        chan struct{}
	settlement  engine.ManualSettlement
	err         error

	source          sourceObservation
	applied         bool
	snapshot        *sessionSnapshot
	draftGeneration uint64
	saveErr         error
	repoint         bool
}

type manualReturned struct{ op *manualCompaction }

// CompactNow admits one settled conversation for manual compaction.
func (m *UI) CompactNow() tea.Cmd {
	failure := func(reason string) tea.Cmd { return func() tea.Msg { return compactNowFailedMsg{Error: reason} } }
	if m.live == nil {
		return failure("live runner is not available")
	}
	if m.manualCompaction != nil || m.liveOperation != nil || m.foreground != nil || m.session.Run.Running ||
		m.sessionRetry != nil || m.unsavedTurnError != nil || m.sessionPersistRunning || len(m.sessionPersistQueue) != 0 ||
		m.sourceConflict || m.rewindRecovery != "" || m.inspectionClosed {
		return failure("session is not settled")
	}
	reservation, err := m.live.ReserveTurn()
	if err != nil {
		return failure(err.Error())
	}
	if len(m.live.ContextSnapshot()) == 0 {
		reservation.Release()
		return func() tea.Msg { return compactNowFinishedMsg{} }
	}
	var id string
	if m.settings != nil && m.settings.Store != nil {
		id = m.session.ID
		ctx, cancel := context.WithTimeout(m.appContext(), sessionSaveCommandTTL)
		record, version, err := m.settings.Store.GetSessionWithVersion(ctx, id)
		cancel()
		if err != nil && !errors.Is(err, db.ErrNotFound) && !errors.Is(err, context.Canceled) {
			reservation.Release()
			slog.ErrorContext(m.appContext(), "check manual compaction source", "err", err)
			return failure("cannot check saved session")
		}
		if err != nil || record.Workspace != m.settings.WorkspaceRoot() {
			reservation.Release()
			return failure("session is not durably saved")
		}
		if version != m.sourceBaseline {
			reservation.Release()
			m.sourceConflict = true
			return failure(sourceConflictNotice)
		}
	}
	ctx, cancel := context.WithCancel(m.appContext())
	op := &manualCompaction{sessionID: id, reservation: reservation, cancel: cancel, done: make(chan struct{}), source: sourceObservation{version: m.sourceBaseline}}
	m.manualCompaction = op
	return func() tea.Msg {
		if !op.claimed.CompareAndSwap(false, true) {
			return nil
		}
		defer close(op.done)
		op.err = errors.New("manual compaction interrupted")
		op.settlement, op.err = reservation.CompactSession(ctx, id)
		return manualReturned{op}
	}
}

func (m *UI) finishManual(op *manualCompaction) tea.Cmd {
	if m.manualCompaction != op || op.applied {
		return nil
	}
	op.applied = true
	op.cancel()
	if e := op.settlement.Settled; e != nil {
		m.session.applyCompactionSettled(teasink.CompactionSettledMsg{CompactionSettled: *e})
	}
	if e := op.settlement.Applied; e != nil {
		m.session.applyCompactionApplied(teasink.CompactionAppliedMsg{TaskID: string(e.TaskID), Depth: e.Depth, MessagesBefore: e.MessagesBefore, MessagesAfter: e.MessagesAfter, BytesTrimmed: e.BytesTrimmed, Engine: e.Engine})
	}
	if op.err != nil {
		m.session.SetErrorToast("compact: " + op.err.Error())
	} else {
		r := op.settlement.Result
		m.applyCompactNowFinished(compactNowFinishedMsg{Before: r.MessagesBefore, After: r.MessagesAfter, BytesTrimmed: r.BytesTrimmed, Engine: r.Engine})
	}
	if op.sessionID == "" {
		m.releaseManual(op)
		return tea.Batch(m.toastExpiryCmd(), m.resumeManualSettings(op))
	}
	return m.persistManual(op)
}

func (m *UI) releaseManual(op *manualCompaction) {
	op.reservation.Release()
	m.manualCompaction = nil
}

const manualAccountingNotice = "Invalid compaction accounting; retry cannot repair it. Export the conversation before quitting."

func (m *UI) persistManual(op *manualCompaction) tea.Cmd {
	if m.session.ID != op.sessionID || m.sourceConflict {
		op.saveErr = db.ErrCheckpointConflict
		return nil
	}
	if op.snapshot == nil {
		snapshot, err := m.sessionSnapshotWithContext(m.live.ContextSnapshot())
		if err != nil {
			op.saveErr = fmt.Errorf("snapshot manual compaction: %w", err)
			if errors.Is(err, engine.ErrInvalidRecordedSessionManualAccounting) {
				m.session.SetErrorToast(manualAccountingNotice)
				return nil
			}
			m.session.SetErrorToast("compact save: snapshot unavailable; correct the draft or export before quitting")
			return nil
		}
		op.snapshot = snapshot
		op.draftGeneration = m.draftGeneration
	}
	op.saveErr = nil
	return m.enqueueSessionPersist(sessionPersistOp{kind: sessionPersistFull, manual: op, snapshot: op.snapshot, sourceObserved: op.source, guarded: true})
}

func (m *UI) finishManualPersist(op *manualCompaction, err error) tea.Cmd {
	if m.manualCompaction != op {
		return nil
	}
	if err != nil {
		op.saveErr = fmt.Errorf("save manual compaction: %w", err)
		if m.sourceConflict {
			// A foreign head is terminal, not a storage retry. Keep the
			// evidence unacknowledged and block local writes until reload.
			m.releaseManual(op)
			m.session.SetErrorToast(sourceConflictNotice)
		} else {
			if !m.inspectionClosed && !errors.Is(err, context.Canceled) {
				slog.ErrorContext(m.appContext(), "save manual compaction", "err", err)
			}
			m.session.SetErrorToast("compact save: not saved; use session recovery to retry")
		}
		return nil
	}
	m.releaseManual(op)
	settings := m.resumeManualSettings(op)
	if op.draftGeneration != m.draftGeneration {
		return tea.Batch(settings, m.enqueueDraftPersist(m.draftGeneration))
	}
	return settings
}

func (m *UI) resumeManualSettings(op *manualCompaction) tea.Cmd {
	if m.inspectionClosed {
		return nil
	}
	if op.repoint {
		if cmd := m.maybeRepoint(); cmd != nil {
			return cmd
		}
	}
	return m.deferModeTargetQueueLaunch(false)
}

// RetryManualCompactionSave never re-executes inference. Only snapshot errors
// permit a fresh snapshot; storage errors retain the original bytes and CAS.
func (m *UI) RetryManualCompactionSave() tea.Cmd {
	op := m.manualCompaction
	if op == nil || op.saveErr == nil || m.sessionSaveRetryUnavailable() != "" {
		return nil
	}
	return m.persistManual(op)
}

// joinManual leaves the reservation and command intact on timeout. Saves
// started here are claimed by the ordinary FIFO drain, not a second writer.
func (m *UI) joinManual(ctx context.Context) error {
	op := m.manualCompaction
	if op == nil {
		return nil
	}
	op.cancel()
	if op.claimed.CompareAndSwap(false, true) {
		m.releaseManual(op)
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-op.done:
	}
	if !op.applied {
		m.finishManual(op)
	} else if op.saveErr != nil {
		m.RetryManualCompactionSave()
	}
	return op.saveErr
}
