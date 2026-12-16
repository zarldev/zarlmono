package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/google/uuid"

	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/options"
)

// sessionHistorySink borrows the store until the turn and persistence FIFO drain.
// Serialized batches stay owned by the runner until a full save acknowledges them.
type sessionHistorySink struct {
	store     *db.Store
	sessionID string
	buffer    *sessionHistoryBuffer
	provider  string
	model     string
	live      *LiveRunner
	capture   *recordedTurnCapture
}

var _ runner.HistorySink = sessionHistorySink{}

func (s sessionHistorySink) Append(_ context.Context, records []runner.ReplayMessage) error {
	values := make([][]byte, len(records))
	for i, record := range records {
		data, err := runner.MarshalReplayMessage(record)
		if err != nil {
			return fmt.Errorf("encode canonical occurrence: %w", err)
		}
		values[i] = data
	}
	s.buffer.mu.Lock()
	defer s.buffer.mu.Unlock()
	s.buffer.pending = append(s.buffer.pending, db.SessionHistoryBatch{ID: uuid.NewString(), Messages: values})
	return nil
}

func (s sessionHistorySink) Request(ctx context.Context, request llm.CompletionRequest) error {
	requestJSON, err := runner.MarshalHistoryRequest(request)
	if err != nil {
		return fmt.Errorf("encode prepared model request: %w", err)
	}
	data, err := json.Marshal(struct {
		Provider string          `json:"provider"`
		Model    string          `json:"model"`
		Request  json.RawMessage `json:"request"`
	}{Provider: s.provider, Model: s.model, Request: requestJSON})
	if err != nil {
		return fmt.Errorf("encode prepared model request: %w", err)
	}
	rendered, current, observer := s.live.requestControlCapture(ctx)
	receipt, err := s.buffer.captureRequest(ctx, s.store, s.sessionID, request, data, rendered, current, observer)
	if err != nil {
		return err
	}
	s.buffer.mu.Lock()
	s.capture.receipt = receipt
	if s.capture.firstReceipt == "" {
		s.capture.firstReceipt = receipt
	}
	s.buffer.mu.Unlock()
	return nil
}

// RunRecordedTurn dispatches a reserved turn with canonical replay capture and
// separately stored prepared model input. The caller first commits its BEFORE
// checkpoint and lends store until the turn and persistence FIFO have drained.
func (r *RuntimeReservation) RunRecordedTurn(ctx context.Context, prompt string, attachments []llm.ContentPart, store *db.Store, sessionID string) error {
	return r.runTurn(ctx, prompt, attachments, r.owner.sessionRecordingOptions(store, sessionID))
}

// ProtectDurableExactContext activates exact-history semantics after the caller
// has committed a qualified fresh conversation boundary. A failed call leaves
// the context unchanged; callers retain the durable boundary and must report it.
func (r *RuntimeReservation) ProtectDurableExactContext() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active || !r.dispatchOnly {
		return ErrRuntimeBusy
	}
	if !r.owner.checkpointTargetSupported(r.owner.RunTarget()) {
		return rewind.ErrTarget
	}
	r.owner.context.mu.Lock()
	defer r.owner.context.mu.Unlock()
	if len(r.owner.context.context) != 0 && !r.owner.context.exact {
		return rewind.ErrTarget
	}
	r.owner.context.exact = true
	return nil
}

// RunRecordedTurn records a session-owned turn when no BEFORE checkpoint can be
// created. Admission and shutdown ownership are identical to RunTurnWithAttachments.
func (l *LiveRunner) RunRecordedTurn(ctx context.Context, prompt string, attachments []llm.ContentPart, store *db.Store, sessionID string) error {
	if !l.admission.enter() {
		return l.admission.rejection()
	}
	defer l.admission.leave()
	return l.runTurnAdmitted(ctx, runner.TaskSpec{Prompt: prompt, Attachments: attachments}, func() {}, l.sessionRecordingOptions(store, sessionID))
}

// Session IDs survive resume and change on forks/new sessions. Hashing keeps
// caller-supplied session names out of provider routing keys and Codex headers.
func sessionPromptCacheKey(sessionID string) string {
	sum := sha256.Sum256([]byte("zarlcode:prompt-cache:" + sessionID))
	return hex.EncodeToString(sum[:])
}

// turnOptionsFactory binds recording to the same frozen target used to build
// this operation's runner. It is never installed on LiveRunner or in a context.
type turnOptionsFactory func(RunTarget) turnRecordingOptions

type childRecordingSinkFactory func(RunTarget) runner.EventSink

type turnRecordingOptions struct {
	root      []options.Option[runner.Runner]
	child     childRecordingSinkFactory
	auxiliary auxiliaryProviderFactory
}

// sessionRecordingOptions creates recording only after actual policy resolution.
func (l *LiveRunner) sessionRecordingOptions(store *db.Store, sessionID string) turnOptionsFactory {
	return func(target RunTarget) turnRecordingOptions {
		capture := &recordedTurnCapture{buffer: l.historyBuffer(sessionID), provider: target.Spec.Name, model: target.Model}
		return turnRecordingOptions{root: []options.Option[runner.Runner]{
			runner.WithPromptCacheKey(sessionPromptCacheKey(sessionID)),
			runner.WithHistorySink(sessionHistorySink{
				store: store, sessionID: sessionID, provider: target.Spec.Name, model: target.Model,
				buffer: capture.buffer, live: l, capture: capture,
			}),
			runner.WithSink(recordedAccountingSink{EventSink: l.sink, capture: capture, provider: target.Spec.Name, model: target.Model}),
		}, auxiliary: newAuxiliaryProviderFactory(capture.settleAuxiliary), child: func(child RunTarget) runner.EventSink {
			return recordedAccountingSink{EventSink: l.sink, capture: capture, provider: child.Spec.Name, model: child.Model}
		}}
	}
}

// sessionHistoryBuffer owns serialized batches, never runner aliases. No writer
// goroutine exists: request capture and the application's save FIFO own writes.
type sessionHistoryBuffer struct {
	mu            sync.Mutex
	pending       []db.SessionHistoryBatch
	control       requestControlState
	accounting    []db.SessionProviderAccounting
	children      []db.SessionChildProviderAccounting
	auxiliaries   []db.SessionAuxiliaryProviderAccounting
	manual        []db.SessionManualProviderAccounting
	accountingErr error
}

func (l *LiveRunner) historyBuffer(sessionID string) *sessionHistoryBuffer {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.historyBuffers == nil {
		l.historyBuffers = make(map[string]*sessionHistoryBuffer)
	}
	buffer, ok := l.historyBuffers[sessionID]
	if !ok {
		buffer = &sessionHistoryBuffer{}
		l.historyBuffers[sessionID] = buffer
	}
	return buffer
}

// RecordedHistory returns independently owned batches through the current
// boundary. A full-save snapshot retains these exact bytes for every retry.
func (l *LiveRunner) RecordedHistory(sessionID string) []db.SessionHistoryBatch {
	buffer := l.historyBuffer(sessionID)
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	batches := make([]db.SessionHistoryBatch, len(buffer.pending))
	for i, batch := range buffer.pending {
		batches[i] = batch.Clone()
	}
	return batches
}

// AcknowledgeRecordedHistory releases only batches included in a successful
// atomic full save. Later occurrences remain pending; repeated acknowledgments
// are harmless. Call only after CommitCompletedTurn/CommitCheckpointTurn succeeds.
func (l *LiveRunner) AcknowledgeRecordedHistory(sessionID string, batches []db.SessionHistoryBatch) {
	buffer := l.historyBuffer(sessionID)
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	buffer.acknowledgeHistoryLocked(batches)
}

func (buffer *sessionHistoryBuffer) acknowledgeHistoryLocked(batches []db.SessionHistoryBatch) {
	included := make(map[string]db.SessionHistoryBatch, len(batches))
	for _, batch := range batches {
		included[batch.ID] = batch
	}
	pending := buffer.pending[:0]
	for _, batch := range buffer.pending {
		committed, ok := included[batch.ID]
		if !ok || !bytes.Equal(batch.RequestJSON, committed.RequestJSON) || !slices.EqualFunc(batch.Messages, committed.Messages, bytes.Equal) {
			pending = append(pending, batch)
		}
	}
	clear(buffer.pending[len(pending):])
	buffer.pending = pending
	if len(buffer.control.notified) != 0 {
		retained := make(map[string]bool)
		for _, batch := range pending {
			for _, data := range batch.Messages {
				record, err := runner.UnmarshalReplayMessage(data)
				if err == nil && record.IsControl() && buffer.control.notified[record.Control.ID] {
					retained[record.Control.ID] = true
				}
			}
		}
		buffer.control.notified = retained
	}
}
