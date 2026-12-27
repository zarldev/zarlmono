package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/zkit/db/gen"
)

// HistoryCheckpoint is a prepared immutable boundary, without a published replay
// head. State is opaque application metadata; Checkpoint.History.StateID must be
// its SHA-256 hex digest. Entries and State are borrowed for the commit only.
type HistoryCheckpoint struct {
	Checkpoint SessionCheckpoint
	Entries    []TranscriptEntry
	State      []byte
	// WriterWaitLimit bounds contention only. Zero keeps the caller's deadline.
	WriterWaitLimit time.Duration
	// Progress is optional and must be fresh for each attempt.
	Progress *CheckpointProgress
}

// CommitBeforeTurn atomically publishes a guarded recovery row, transcript,
// retained replay/request batches and a BEFORE checkpoint. An absent transcript
// may only be promoted from an empty initial session. Existing sessions must
// match both observed content and revision. expectedActive is retained for API
// compatibility but ignored; workspace selection is not source ownership.
// A failed publication rolls everything back; callers acknowledge batches only
// after success. Reusing a checkpoint identity conflicts rather than dispatching
// again after an ambiguous commit.
func (s *Store) CommitBeforeTurn(ctx context.Context, record SessionRecord, update TranscriptUpdate, boundary HistoryCheckpoint, expectedActive string, expected SessionContentVersion, history ...SessionHistoryBatch) error {
	_, err := s.CommitBeforeTurnVersioned(ctx, record, update, boundary, expectedActive, expected, history...)
	return err
}

// CommitBeforeTurnVersioned retains every BEFORE publication guard and returns
// the resulting row version from that transaction, only after it commits.
func (s *Store) CommitBeforeTurnVersioned(ctx context.Context, record SessionRecord, update TranscriptUpdate, boundary HistoryCheckpoint, expectedActive string, expected SessionContentVersion, history ...SessionHistoryBatch) (SessionContentVersion, error) {
	return s.commitBeforeTurnVersioned(ctx, record, update, boundary, expectedActive, expected, SessionAccountingBatch{}, history)
}

func (s *Store) commitBeforeTurnVersioned(ctx context.Context, record SessionRecord, update TranscriptUpdate, boundary HistoryCheckpoint, expectedActive string, expected SessionContentVersion, accounting SessionAccountingBatch, history []SessionHistoryBatch) (SessionContentVersion, error) {
	checkpoint := boundary.Checkpoint
	if len(checkpoint.Payload) > CheckpointPayloadLimit {
		return SessionContentVersion{}, ErrCheckpointQuota
	}
	if !checkpointMetadataValid(checkpoint) || checkpoint.SessionID != record.ID || checkpoint.SourceSessionID != record.ID ||
		checkpoint.Workspace != record.Workspace || update.SessionID != record.ID || update.Workspace != record.Workspace ||
		checkpoint.SourceRevision != update.Revision || checkpoint.History.StateID != historyDigest(boundary.State) {
		return SessionContentVersion{}, ErrCheckpointCorrupt
	}
	checkpoint.CreatedAt = time.Now().Truncate(time.Millisecond)
	var proof *verifiedReplay
	waitCtx := ctx
	if boundary.WriterWaitLimit > 0 {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, boundary.WriterWaitLimit)
		defer cancel()
	}
	started := time.Now()
	progress := boundary.Progress
	if progress != nil {
		progress.waiting.Store(true)
		defer progress.finishWait(started)
	}
	version, err := s.writeWithWriterDeadline(ctx, waitCtx, record.ID, expected, func(tx *Store) error {
		if progress != nil {
			progress.finishWait(started)
			tx.progress = progress
		}
		metadata, err := tx.q.GetSessionTranscript(ctx, record.ID)
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrNotFound
		}
		if errors.Is(err, ErrNotFound) && update.Revision == 0 && update.ExpectedRevision == 0 && len(update.Entries) == 0 && len(boundary.Entries) == 0 {
			if err := tx.establishInitialCheckpointSource(ctx, record, checkpoint, expectedActive, expected); err != nil {
				return err
			}
			if err := tx.q.SetHistoryHead(ctx, gen.SetHistoryHeadParams{SessionID: record.ID, Kind: replayHistoryKind, Head: ""}); err != nil {
				return err
			}
			if err := tx.saveSessionHistory(ctx, record.ID, history); err != nil {
				return err
			}
		} else {
			if err != nil {
				return err
			}
			if metadata.Revision < 0 || metadata.FormatVersion <= 0 {
				return ErrTranscriptCorrupt
			}
			if uint64(metadata.Revision) != update.ExpectedRevision {
				return ErrTranscriptConflict
			}
			// A settled transcript usually has no delta. The writer lock and
			// session CAS above cover the whole transaction. Save only the
			// recovery row and replay batches, then verify the full transcript
			// once below. Never overwrite entries before checking their integrity.
			if update.Revision == update.ExpectedRevision && len(update.Entries) == 0 {
				if err := tx.checkCheckpointWorkspace(ctx, record.ID, record.Workspace); err != nil {
					return err
				}
				if err := tx.SaveSession(ctx, record); err != nil {
					return err
				}
				if err := tx.saveSessionHistory(ctx, record.ID, history); err != nil {
					return err
				}
			} else if err := tx.updateCheckedTranscriptTx(ctx, update, &record, true, history); err != nil {
				return err
			}
		}
		// Verify that the immutable display prefix is the complete committed
		// transcript, not a caller-selected partial or stale representation.
		if err := tx.checkCheckpointWorkspace(ctx, record.ID, record.Workspace); err != nil {
			return err
		}
		stored, err := tx.getSessionTranscript(ctx, record.ID)
		if err != nil {
			return err
		}
		if stored.FormatVersion != SessionTranscriptFormatVersion {
			return ErrCheckpointCorrupt
		}
		if stored.Revision != update.Revision {
			return ErrCheckpointConflict
		}
		if stored.Checksum != transcriptChecksum(record.ID, update.Revision, boundary.Entries) {
			return ErrTranscriptConflict
		}
		// A transcript update already stored the immutable chain. Borrow its
		// head only until publication verifies it against the complete boundary.
		head, err := tx.q.GetHistoryHead(ctx, gen.GetHistoryHeadParams{SessionID: record.ID, Kind: transcriptHistoryKind})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read transcript history head: %w", err)
		}
		if err == nil && (head == "") != (len(boundary.Entries) == 0) {
			return ErrCheckpointCorrupt
		}
		checkpoint.History, err = tx.captureSessionHistory(ctx, record.ID, boundary.Entries, boundary.State, head)
		if err != nil {
			return err
		}
		proof, err = tx.replayBoundary(ctx, checkpoint.History.ReplayHead)
		if err != nil {
			return err
		}
		checkpoint.Checksum = checkpointChecksum(checkpoint)
		if err := tx.publishCheckedCheckpoint(ctx, checkpoint, boundary.Entries); err != nil {
			return err
		}
		if err := tx.saveSessionProviderAccounting(ctx, record.ID, accounting.Roots); err != nil {
			return err
		}
		if err := tx.saveSessionChildProviderAccounting(ctx, record.ID, accounting.Children); err != nil {
			return err
		}
		if err := tx.saveSessionAuxiliaryProviderAccounting(ctx, record.ID, accounting.Auxiliaries); err != nil {
			return err
		}
		if err := tx.saveSessionManualProviderAccounting(ctx, record.ID, accounting.Manual); err != nil {
			return err
		}
		// A trigger may change immutable rows during publication. Do not
		// commit a checkpoint whose verification was invalidated mid-write.
		if proof != nil && proof.epoch != tx.writer.epoch.Load() {
			return ErrCheckpointCorrupt
		}
		return nil
	})
	if err == nil && proof != nil {
		s.writer.last.Store(proof)
	}
	return version, err
}
