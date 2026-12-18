package engine

import (
	"context"
	"errors"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

// ErrSavedSessionInspectionUnavailable means storage could not provide trusted
// saved history. It deliberately omits backend diagnostics and private payloads.
var ErrSavedSessionInspectionUnavailable = errors.New("saved history unavailable or integrity check rejected")

// SavedSessionReader supplies the two read-only storage operations used by inspection.
// The resume-state read pairs the row, canonical history and version atomically;
// checkpoint discovery is a separate, non-authoritative read.
type SavedSessionReader interface {
	GetSessionResumeState(context.Context, string) (db.SessionResumeState, error)
	ListSessionCheckpoints(context.Context, string) ([]db.CheckpointSummary, error)
}

// SavedSessionInspection is an independently owned read-only observation, not a
// resume validation, execution lease, or authority to retry unfinished work.
// Pending input may have been submitted; checkpoint summaries require fresh validation.
type SavedSessionInspection struct {
	ID                 string
	Workspace          string
	ContentVersion     db.SessionContentVersion
	HasTranscript      bool
	Thread             transcript.Thread
	UnfinishedEntries  int
	PendingText        string
	PendingAttachments []llm.ContentPart
	DraftAvailable     bool
	Checkpoints        []db.CheckpointSummary
	ListingAvailable   bool
}

// InspectSavedSession reads a saved history without repair, activation, or provider
// construction. Unsupported drafts and unavailable checkpoint discovery do not hide
// valid canonical history. Errors contain no stored payloads or SQL diagnostics.
func InspectSavedSession(ctx context.Context, reader SavedSessionReader, id, workspace string) (SavedSessionInspection, error) {
	state, err := reader.GetSessionResumeState(ctx, id)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return SavedSessionInspection{}, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return SavedSessionInspection{}, context.DeadlineExceeded
		}
		if errors.Is(err, db.ErrNotFound) {
			return SavedSessionInspection{}, db.ErrNotFound
		}
		return SavedSessionInspection{}, ErrSavedSessionInspectionUnavailable
	}
	if state.Session.ID != id || state.Session.Workspace != workspace {
		return SavedSessionInspection{}, transcript.ErrInvalidCheckpoint
	}
	result := SavedSessionInspection{ID: id, Workspace: workspace, ContentVersion: state.ContentVersion}
	if state.Transcript != nil {
		if state.Transcript.SessionID != id || state.Transcript.FormatVersion != db.SessionTranscriptFormatVersion {
			return SavedSessionInspection{}, transcript.ErrInvalidCheckpoint
		}
		records := savedTranscriptRecords(state.Transcript.Entries)
		result.Thread, err = transcript.InspectRecords(state.Transcript.Revision, records)
		if err != nil {
			return SavedSessionInspection{}, transcript.ErrInvalidCheckpoint
		}
		result.HasTranscript = true
		result.UnfinishedEntries = result.Thread.UnfinishedEntryCount()
	}
	result.PendingText, err = draft.Decode(state.Session.PendingJSON)
	if err == nil {
		result.PendingAttachments, err = draft.DecodeAttachments(state.Session.PendingJSON)
	}
	result.DraftAvailable = err == nil
	if err != nil {
		result.PendingText = ""
		result.PendingAttachments = nil
	}
	result.Checkpoints, err = reader.ListSessionCheckpoints(ctx, id)
	result.ListingAvailable = err == nil
	if err != nil {
		result.Checkpoints = nil
	} else {
		result.Checkpoints = append([]db.CheckpointSummary(nil), result.Checkpoints...)
	}
	return result, nil
}

func savedTranscriptRecords(entries []db.TranscriptEntry) []transcript.Record {
	records := make([]transcript.Record, len(entries))
	for i, entry := range entries {
		records[i] = transcript.Record{
			Sequence: entry.Sequence, ID: entry.EntryID, ParentID: entry.ParentID,
			TurnID: entry.TurnID, Kind: entry.Kind, Revision: entry.Revision, Payload: entry.PayloadJSON,
		}
	}
	return records
}
