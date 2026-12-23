package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/options"
)

// Continuation owns a fresh runner for one explicit submission to a settled
// exact session. It borrows the store and workspace until Close succeeds. Open only
// after draining and closing the previous frontend. No background writer or
// event pump runs here; the caller drives the same versioned rows in order.
type Continuation struct {
	gate     sync.Mutex
	active   chan struct{}
	cancel   context.CancelFunc
	store    *db.Store
	live     *LiveRunner
	original PreparedSavedSession
	record   db.SessionRecord
	sink     *TurnRecorder
	usage    SessionUsageSnapshot
	diffs    map[string]string
	version  db.SessionContentVersion
	pending  *TurnWrite
	saveErr  error
	closing  int
	consumed bool
	closed   bool
}

// OpenContinuation validates stored data and activates the caller's matching
// provider without invoking it. It neither rebuilds credentials from history
// nor infers a new target. A draft remains unsent until explicitly submitted.
func OpenContinuation(ctx context.Context, store *db.Store, id string, ws code.Workspace, target TargetUpdate, opts ...options.Option[LiveRunner]) (*Continuation, error) {
	state, err := store.GetSessionResumeState(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("read continuation: %w", err)
	}
	prepared, err := PrepareSavedSession(state, id, ws.Root())
	if err != nil {
		return nil, err
	}
	s := prepared.Snapshot()
	if s.ExactHead == nil || s.ExactHead.SettledTurnID == "" || s.RecoveryNeeded {
		return nil, rewind.ErrInvalid
	}
	if s.ExactHead.PendingCheckpointID != "" {
		return nil, ErrRuntimeBusy
	}
	if target.Provider.Name() != s.ExactHead.Target.Provider {
		return nil, rewind.ErrTarget
	}
	c := &Continuation{store: store, original: prepared, record: state.Session, version: s.ContentVersion}
	if len(c.record.LastUsageJSON) != 0 {
		if err := json.Unmarshal(c.record.LastUsageJSON, &c.usage); err != nil {
			return nil, fmt.Errorf("decode continuation usage: %w", ErrSavedSession)
		}
	}
	if len(c.record.DiffBodiesJSON) != 0 {
		if err := json.Unmarshal(c.record.DiffBodiesJSON, &c.diffs); err != nil {
			return nil, fmt.Errorf("decode continuation diffs: %w", ErrSavedSession)
		}
	}
	c.sink = NewTurnRecorder(s.Transcript, transcript.UserSubmitted{})
	c.sink.boundary = TurnBoundary{SessionID: id, Generation: 1}
	c.live = NewLiveRunner(target.Provider, ws, target.Spec.Model, append(opts, WithLiveSink(c.sink))...)
	target.Window = s.ExactHead.Target.Window
	c.live.ApplyTarget(target)
	limits := c.live.RunTarget()
	c.live.SetLimits(s.ExactHead.Target.Reserve, limits.MaxIter, limits.SpawnMaxIter, limits.SpawnDepth)
	c.live.SetPlanMode(s.ExactHead.Target.PlanMode)
	if err := c.activate(ctx, s); err != nil {
		return nil, errors.Join(err, c.live.Close(context.WithoutCancel(ctx)))
	}
	if err := c.recoverControls(ctx); err != nil {
		return nil, errors.Join(err, c.live.Close(context.WithoutCancel(ctx)))
	}
	return c, nil
}

func (c *Continuation) recoverControls(ctx context.Context) error {
	s := &c.original.snapshot
	controls, err := ReadRequestControls(ctx, c.store, s.ID)
	if err != nil {
		return err
	}
	thread, err := transcript.ReconcileControls(s.Transcript, controls)
	if err != nil || thread.Revision() == s.StoredRevision {
		return err
	}
	update, err := TranscriptUpdate(c.record, s.StoredRevision, thread)
	if err != nil {
		return err
	}
	c.record.ContextJSON, err = s.ExactHead.WithTranscriptRevision(thread.Revision())
	if err != nil {
		return err
	}
	row := TurnWrite{Record: c.record, Transcript: update, Exact: true}
	version, err := row.Complete(ctx, c.store, c.version)
	if err != nil {
		return fmt.Errorf("recover continuation controls: %w", err)
	}
	c.version, s.ContentVersion = version, version
	s.Transcript, s.StoredRevision, s.ExactHead.Revision = thread, thread.Revision(), thread.Revision()
	c.sink.reducer = transcript.NewReducerFrom(thread)
	return nil
}

func (c *Continuation) activate(ctx context.Context, s SavedSessionSnapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := c.live.ReserveRuntime()
	if err != nil {
		return err
	}
	defer r.Release()
	return r.RestoreSessionConversation(s.Context, s.ExactHead.Target, s.Plan, c.live.RunTarget(), s.MCPActivations)
}

// Restored returns an independent snapshot of the original handoff, not a
// mutable view of the running turn.
func (c *Continuation) Restored() SavedSessionSnapshot { return c.original.Snapshot() }

// Continue submits a distinct prompt once. An unsent composer draft is not
// automatically included in the request. The caller cancels work via ctx;
// the final storage attempt has a separate bounded cleanup lifetime.
func (c *Continuation) Continue(ctx context.Context, prompt string) error {
	ctx, err := c.begin(ctx, false)
	if err != nil {
		return err
	}
	defer c.finish()
	if strings.TrimSpace(prompt) == "" {
		return transcript.ErrInvalidEvent
	}
	r, err := c.live.ReserveTurn()
	if err != nil {
		return err
	}
	defer r.Release()
	unclaimed, err := c.claimTurn(ctx, r, prompt)
	if err != nil {
		return fmt.Errorf("save BEFORE checkpoint: %w", err)
	}
	c.consumed = true
	ctx = WithToolOutputSession(ctx, c.record.ID)
	if err := r.RunRecordedTurn(ctx, prompt, nil, c.store, c.record.ID); err != nil {
		// A reservation error precedes execution. Release only this BEFORE
		// claim, preserving the original exact head and independent draft.
		c.pending = &unclaimed
		return errors.Join(fmt.Errorf("dispatch continuation: %w", err), c.finalSave(ctx))
	}
	// RunRecordedTurn joins the child group. All callbacks are synchronous,
	// so only now is the equivalent of the TUI's AfterEvents marker applied.
	var outcome error
	if failure := c.sink.outcome; failure != nil {
		outcome = failure
		if failure.Reason == runner.TerminalCancelled {
			outcome = errors.Join(failure, ctx.Err())
		}
	}
	if err := c.capture(); err != nil {
		c.saveErr = err
		return errors.Join(outcome, err)
	}
	return errors.Join(outcome, c.finalSave(ctx))
}

func (c *Continuation) finalSave(ctx context.Context) error {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.pending.SaveBudget())
	defer cancel()
	return c.commit(saveCtx)
}

// claimTurn saves the BEFORE checkpoint and returns the original row so a
// rejected dispatch can release the claim without changing the saved draft.
func (c *Continuation) claimTurn(ctx context.Context, r *RuntimeReservation, prompt string) (TurnWrite, error) {
	s := c.original.snapshot
	checkpoint, err := s.Transcript.CaptureCheckpoint()
	if err != nil {
		return TurnWrite{}, err
	}
	messages, target, err := r.Snapshot()
	if err != nil {
		return TurnWrite{}, err
	}
	plan, err := r.PlanSnapshot()
	if err != nil {
		return TurnWrite{}, err
	}
	submission := transcript.UserSubmitted{EntryID: uuid.NewString(), Text: prompt}
	input := rewind.CaptureInput{
		ID: uuid.NewString(), SessionID: s.ID, Workspace: s.Workspace,
		Transcript: checkpoint, Context: messages, Target: target, Plan: plan,
		Boundary: rewind.Boundary{PromptID: submission.EntryID, PromptText: submission.Text,
			SettledTurnID: s.ExactHead.SettledTurnID, EventWatermark: s.ExactHead.EventWatermark},
	}
	// The checkpoint already retains this submission. PendingJSON belongs
	// to the unsent composer draft, even across interruption or save failure.
	update, err := TranscriptUpdate(c.record, s.StoredRevision, s.Transcript)
	if err != nil {
		return TurnWrite{}, err
	}
	unclaimed := TurnWrite{Record: c.record, Exact: true, Transcript: update}
	version, err := unclaimed.Before(ctx, c.store, input, s.ID, c.version)
	if err != nil {
		return TurnWrite{}, err
	}
	c.version = version
	c.sink.prompt = submission
	return unclaimed, nil
}

func (c *Continuation) capture() error {
	s := c.sink
	s.mu.Lock()
	defer s.mu.Unlock()
	s.boundary.Applied = true
	s.finishJoinedChildren()
	if s.err != nil {
		return s.err
	}
	if !s.boundary.Ready(c.record.ID) || len(s.tasks) != 0 {
		return transcript.ErrCheckpointUnsettled
	}
	thread := s.reducer.Thread()
	if _, err := thread.CaptureCheckpoint(); err != nil {
		return err
	}
	record := c.record
	target := checkpointTarget(c.live.RunTarget())
	record.Provider, record.Model = target.Provider, target.Model
	record.MessageCount = thread.MessageCount()
	var err error
	record.ContextJSON, err = rewind.EncodeResume(thread.Revision(), c.live.ContextSnapshot(), target, s.boundary.TurnID, thread.Revision(), rewind.InitialContinuation{})
	if err != nil {
		return err
	}
	record.MCPActivationsJSON, err = c.live.MCPActivations().Encode()
	if err != nil {
		return err
	}
	if err := c.captureDetails(&record); err != nil {
		return err
	}
	update, err := TranscriptUpdate(record, c.original.snapshot.StoredRevision, thread)
	if err != nil {
		return err
	}
	history, accounting, err := c.live.RecordedHistoryWithAccountingBatch(record.ID)
	if err != nil {
		return err
	}
	c.pending = &TurnWrite{Record: record, Exact: true, Transcript: update, History: history, Accounting: accounting}
	s.boundary.Saving = true
	return nil
}

func (c *Continuation) captureDetails(record *db.SessionRecord) error {
	plan := c.live.planStore.GetPlan()
	record.PlanTotalCount, record.PlanCompletedCount = len(plan.Steps), 0
	for _, step := range plan.Steps {
		if step.Status == code.StepStatuses.COMPLETED {
			record.PlanCompletedCount++
		}
	}
	var err error
	record.PlanJSON, err = json.Marshal(plan)
	if err != nil {
		return err
	}
	if len(c.sink.diffs) != 0 {
		if c.diffs == nil {
			c.diffs = make(map[string]string)
		}
		maps.Copy(c.diffs, c.sink.diffs)
		record.ChangedFileCount = len(c.diffs)
		record.DiffBodiesJSON, err = json.Marshal(c.diffs)
		if err != nil {
			return err
		}
	}
	c.sink.usage.apply(&c.usage, record.Provider, record.Model)
	record.LastUsageJSON, err = json.Marshal(c.usage)
	return err
}

// RetrySave retries only the retained full row. It cannot invoke a provider.
func (c *Continuation) RetrySave(ctx context.Context) error {
	ctx, err := c.begin(ctx, true)
	if err != nil {
		return err
	}
	defer c.finish()
	return c.commit(ctx)
}

func (c *Continuation) commit(ctx context.Context) error {
	row := c.pending
	// Only a dispatched turn has a terminal boundary and accounting to ACK.
	if c.sink.boundary.Applied && !c.sink.boundary.AcceptsReceipt(c.record.ID, row.Record.ID, 1) {
		c.saveErr = db.ErrCheckpointConflict
		return c.saveErr
	}
	version, err := row.Complete(ctx, c.store, c.version)
	if err != nil {
		c.saveErr = fmt.Errorf("save continuation: %w", err)
		return c.saveErr
	}
	if c.sink.boundary.Applied {
		c.live.AcknowledgeRecordedHistoryWithAccountingBatch(row.Record.ID, row.History, row.Accounting)
	}
	c.version, c.pending, c.saveErr = version, nil, nil
	c.sink.boundary.Saving = false
	return nil
}

// TurnError describes a terminal execution outcome independently of storage.
// Provider error strings may contain private context and are not exposed here.
type TurnError struct {
	Reason runner.TerminalReason
	Cause  runner.TerminalCause
}

func (e *TurnError) Error() string { return "continuation ended: " + string(e.Reason) }

// begin grants exclusive ownership of the submission and pending row. Close
// can cancel that owner but cannot release its dependencies before finish.
func (c *Continuation) begin(ctx context.Context, retry bool) (context.Context, error) {
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.active != nil || c.closing != 0 || (retry && c.pending == nil) || (!retry && (c.closed || c.consumed)) {
		return nil, ErrRuntimeBusy
	}
	c.active = make(chan struct{})
	ctx, c.cancel = context.WithCancel(ctx)
	return ctx, nil
}

func (c *Continuation) finish() {
	c.gate.Lock()
	defer c.gate.Unlock()
	c.cancel()
	close(c.active)
	c.active, c.cancel = nil, nil
}

// Close permanently rejects dispatch and joins the current owner. Rejoin after
// a deadline. On a final write error keep the store open, call RetrySave to
// settle the frozen row, then Close again. No retry may overlap a closer.
func (c *Continuation) Close(ctx context.Context) error {
	c.gate.Lock()
	c.closed = true
	c.closing++
	defer func() {
		c.gate.Lock()
		c.closing--
		c.gate.Unlock()
	}()
	active := c.active
	if active != nil {
		c.cancel()
	}
	c.gate.Unlock()
	if active != nil {
		select {
		case <-active:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.Join(c.saveErr, c.live.Close(ctx))
}
