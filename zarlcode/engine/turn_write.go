package engine

import (
	"context"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/db"
)

// TurnWrite is one full row in the session owner's persistence sequence. Its
// slices belong to that row until a successful receipt or explicit discard.
// Commit methods run synchronously; they do not start another writer.
type TurnWrite struct {
	Record     db.SessionRecord
	Transcript db.TranscriptUpdate
	Exact      bool
	History    []db.SessionHistoryBatch
	Accounting db.SessionAccountingBatch
	// BeforeProgress, when supplied, belongs to this attempt only.
	BeforeProgress *db.CheckpointProgress
}

// MaxTurnSaveTime bounds a single durable save, leaving time for dependent
// cleanup within the application's 30-second shutdown window.
const MaxTurnSaveTime = 15 * time.Second

// SaveBudget scales full saves with already captured work, without rereading
// history or marshaling it twice. Allow 64 MiB/s and 4K records/s for multiple
// encoding, hashing and SQLite passes, in addition to the small-write budget.
func (w TurnWrite) SaveBudget() time.Duration {
	const maxBytes = 1 << 30
	r := w.Record
	bytes := int64(0)
	for _, blob := range [][]byte{r.ContextJSON, r.PendingJSON, r.DiffBodiesJSON, r.PlanJSON, r.LastUsageJSON, r.MCPActivationsJSON} {
		bytes += int64(min(len(blob), maxBytes))
	}
	for _, entry := range w.Transcript.Entries {
		bytes += int64(min(len(entry.PayloadJSON), maxBytes))
	}
	for _, batch := range w.History {
		bytes += int64(min(len(batch.RequestJSON), maxBytes))
		for _, message := range batch.Messages {
			bytes += int64(min(len(message), maxBytes))
		}
	}
	entries := min(max(r.MessageCount, len(w.Transcript.Entries)), 64<<10)
	return min(MaxTurnSaveTime, 2*time.Second+time.Duration(min(bytes, maxBytes))*time.Second/(64<<20)+time.Duration(entries)*time.Second/4096)
}

// Limit SQLite contention independently of verification. A larger history
// should never make the UI wait longer for an unrelated writer.
const beforeWriterWait = 4 * time.Second

// BeforeBudget allows for the session's recent processing time (excluding
// waiting for the writer) plus admission, within the overall shutdown bound.
func (w TurnWrite) BeforeBudget(previous time.Duration) time.Duration {
	budget := max(w.SaveBudget(), 3*min(max(previous, 0), MaxTurnSaveTime))
	if w.Exact {
		// A compact transcript may still need a full replay scan on restart.
		budget = max(budget, 5*time.Second) + beforeWriterWait
	}
	return min(MaxTurnSaveTime, budget)
}

// Before commits the pending prompt, recovery row and immutable checkpoint
// together. Only a successful receipt permits the reserved turn to run.
func (w TurnWrite) Before(ctx context.Context, store *db.Store, input rewind.CaptureInput, active string, expected db.SessionContentVersion) (db.SessionContentVersion, error) {
	if !w.Exact {
		return w.Complete(ctx, store, expected)
	}
	if initial := input.Boundary.InitialContinuation; initial != (rewind.InitialContinuation{}) {
		branch, err := store.GetSessionBranch(ctx, input.SessionID)
		if err != nil {
			return db.SessionContentVersion{}, err
		}
		if !initial.Matches(branch) {
			return db.SessionContentVersion{}, rewind.ErrInvalid
		}
	}
	checkpoint, err := rewind.PrepareHistory(input)
	if err != nil {
		return db.SessionContentVersion{}, err
	}
	checkpoint.WriterWaitLimit = beforeWriterWait
	checkpoint.Progress = w.BeforeProgress
	w.Record.ContextJSON, err = rewind.ClaimResume(w.Record.ContextJSON, input.ID)
	if err != nil {
		return db.SessionContentVersion{}, err
	}
	return store.CommitBeforeTurnWithAccountingBatchVersioned(ctx, w.Record, w.Transcript, checkpoint, active, expected, w.Accounting, w.History...)
}

// Complete advances the paired transcript and context from the observed source.
// A retry reuses this row, never the dispatch that produced it.
func (w TurnWrite) Complete(ctx context.Context, store *db.Store, expected db.SessionContentVersion) (db.SessionContentVersion, error) {
	if w.Exact {
		return store.CommitCheckpointTurnWithAccountingBatchVersioned(ctx, w.Record, w.Transcript, expected, w.Accounting, w.History...)
	}
	return store.CommitCompletedTurnWithAccountingBatchVersioned(ctx, w.Record, w.Transcript, expected, w.Accounting, w.History...)
}

// TranscriptUpdate captures changed occurrences in canonical order for the
// given session and expected durable revision.
func TranscriptUpdate(record db.SessionRecord, expected uint64, thread transcript.Thread) (db.TranscriptUpdate, error) {
	records, err := thread.RecordsSince(expected)
	if err != nil {
		return db.TranscriptUpdate{}, err
	}
	entries := make([]db.TranscriptEntry, len(records))
	for i, saved := range records {
		entries[i] = db.TranscriptEntry{
			Sequence: saved.Sequence, EntryID: saved.ID, ParentID: saved.ParentID,
			TurnID: saved.TurnID, Kind: saved.Kind, PayloadJSON: saved.Payload, Revision: saved.Revision,
		}
	}
	return db.TranscriptUpdate{
		SessionID: record.ID, Workspace: record.Workspace, Label: record.Label,
		LabelManual: record.LabelManual, AgentName: record.AgentName,
		Provider: record.Provider, Model: record.Model, MessageCount: thread.MessageCount(),
		CreatedAt: record.CreatedAt, ExpectedRevision: expected, Revision: thread.Revision(), Entries: entries,
	}, nil
}

// TurnBoundary identifies one submission through execution, in-band event
// application and full-save acknowledgement. The frontend owns serialization.
type TurnBoundary struct {
	SessionID  string
	Generation uint64
	TurnID     string
	Ended      bool
	Applied    bool
	Saving     bool
}

// Matches rejects late messages even when the same session was reopened.
func (b TurnBoundary) Matches(active, session string, generation uint64) bool {
	return generation != 0 && generation == b.Generation && session == b.SessionID && active == session
}

// Ready requires both the matching root terminal and application through the
// post-drain marker. Neither event on its own authorizes a save.
func (b TurnBoundary) Ready(active string) bool {
	return b.SessionID == active && b.TurnID != "" && b.Ended && b.Applied && !b.Saving
}

// AcceptsReceipt identifies a pending full save, not a delivery, draft or
// partial-transcript acknowledgement. A matching error is still a failure.
func (b TurnBoundary) AcceptsReceipt(active, session string, generation uint64) bool {
	return b.Matches(active, session, generation) && b.Saving && b.Ended && b.Applied && b.TurnID != ""
}
