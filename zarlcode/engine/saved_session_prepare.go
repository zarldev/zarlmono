package engine

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
)

// ErrSavedSession identifies an unusable stored session without exposing its contents.
var ErrSavedSession = errors.New("saved session unavailable")

// ErrSavedSessionWorkspace identifies a workspace mismatch without exposing paths.
var ErrSavedSessionWorkspace = errors.New("session belongs to workspace outside the requested scope")

// ErrSavedSessionTranscriptMissing identifies a legacy session without canonical
// history or protected draft-only state.
var ErrSavedSessionTranscriptMissing = errors.New("session transcript not found")

// SavedSessionPreparationError classifies a rejected stored snapshot. ExactAttempt
// reflects the originally observed context shape, even if an earlier field fails.
type SavedSessionPreparationError struct {
	exactAttempt bool
	identity     error
}

func (e *SavedSessionPreparationError) Error() string { return e.identity.Error() }
func (e *SavedSessionPreparationError) Unwrap() error { return e.identity }

// ExactAttempt reports the originally observed representation, not whether
// preparation succeeded or a fallback conversation may be activated.
func (e *SavedSessionPreparationError) ExactAttempt() bool { return e.exactAttempt }

func preparationError(exact bool, identity error) error {
	return &SavedSessionPreparationError{exactAttempt: exact, identity: identity}
}

// SavedSessionSnapshot is an owned copy of the prepared semantic data. Its exact
// head is absent for legacy context; neither it nor its collections alias storage.
type SavedSessionSnapshot struct {
	ID                string
	Workspace         string
	PlanAvailable     bool
	DraftAvailable    bool
	Context           []llm.Message
	ExactHead         *rewind.ResumeState
	Plan              code.Plan
	MCPActivations    MCPActivations
	Transcript        transcript.Thread
	DraftText         string
	DraftAttachments  []llm.ContentPart
	RejectedDraftJSON []byte
	Continuation      bool
	TranscriptPresent bool
	StoredRevision    uint64
	RecoveryNeeded    bool
	ContentVersion    db.SessionContentVersion
}

// PreparedSavedSession holds a validated, in-memory preparation, not permission
// to execute or evidence that staged transcript recovery has been persisted.
type PreparedSavedSession struct{ snapshot SavedSessionSnapshot }

// Snapshot returns independently owned semantic data on every call.
func (p PreparedSavedSession) Snapshot() SavedSessionSnapshot {
	s := p.snapshot
	s.Context = llm.CloneMessages(s.Context)
	if s.ExactHead != nil {
		head := *s.ExactHead
		head.Context = llm.CloneMessages(head.Context)
		s.ExactHead = &head
	}
	s.Plan.Steps = append([]code.PlanStep(nil), s.Plan.Steps...)
	s.Transcript = transcript.NewBuilderFrom(s.Transcript).Thread()
	s.DraftAttachments = llm.CloneContentParts(s.DraftAttachments)
	s.RejectedDraftJSON = append([]byte(nil), s.RejectedDraftJSON...)
	return s
}

// PrepareSavedSession decodes already-read storage without I/O, activation, or
// persistence. A higher layer must reconcile controls and commit any repair.
func PrepareSavedSession(state db.SessionResumeState, id, workspace string) (PreparedSavedSession, error) {
	rec := state.Session
	exact := strings.HasPrefix(strings.TrimSpace(string(rec.ContextJSON)), "{")
	fail := func(identity error) (PreparedSavedSession, error) {
		return PreparedSavedSession{}, preparationError(exact, identity)
	}
	if rec.ID != id {
		return fail(ErrSavedSession)
	}
	if rec.Workspace != workspace {
		return fail(errors.Join(ErrSavedSession, ErrSavedSessionWorkspace))
	}
	activations, err := DecodeMCPActivations(rec.MCPActivationsJSON)
	if err != nil {
		return fail(ErrMCPActivations)
	}
	s := SavedSessionSnapshot{ID: rec.ID, Workspace: rec.Workspace, PlanAvailable: true, DraftAvailable: true,
		MCPActivations: activations, ContentVersion: state.ContentVersion, Continuation: state.Branch != nil, TranscriptPresent: state.Transcript != nil}
	if exact {
		head, err := rewind.DecodeResume(rec.ContextJSON)
		if err != nil {
			return fail(rewind.ErrInvalid)
		}
		if head.Target.Provider != rec.Provider || head.Target.Model != rec.Model {
			return fail(rewind.ErrTarget)
		}
		s.ExactHead = &head
		s.Context = head.Context
	} else if len(rec.ContextJSON) > 0 {
		s.Context, err = rewind.DecodeLegacyContext(rec.ContextJSON, rec.Provider)
		if err != nil {
			return fail(errors.Join(ErrSavedSession, rewind.ErrInvalid))
		}
	}
	if !decodeSavedPlan(rec.PlanJSON, &s.Plan) {
		if exact {
			return fail(rewind.ErrInvalid)
		}
		s.PlanAvailable = false
	}
	text, err := draft.Decode(rec.PendingJSON)
	if err != nil {
		if exact {
			return fail(rewind.ErrInvalid)
		}
		s.RejectedDraftJSON = append([]byte(nil), rec.PendingJSON...)
		s.DraftAvailable = false
	} else {
		s.DraftText = text
		s.DraftAttachments, err = draft.DecodeAttachments(rec.PendingJSON)
		if err != nil {
			return fail(ErrSavedSession)
		}
	}
	if state.Branch != nil && state.Branch.SessionID != id {
		return fail(rewind.ErrInvalid)
	}
	if s.ExactHead != nil && s.ExactHead.InitialContinuation != (rewind.InitialContinuation{}) {
		if state.Branch == nil || !s.ExactHead.InitialContinuation.Matches(*state.Branch) {
			return fail(rewind.ErrInvalid)
		}
	}
	if state.Branch != nil && (s.ExactHead == nil || (s.ExactHead.SettledTurnID == "" && s.ExactHead.InitialContinuation == (rewind.InitialContinuation{}))) {
		return fail(rewind.ErrInvalid)
	}
	if state.Transcript == nil {
		if exact {
			return fail(rewind.ErrInvalid)
		}
		// Legacy saves can contain completed model context alongside a draft
		// before any transcript was written. Keep TranscriptPresent false:
		// model messages are not a canonical transcript.
		if !rec.HasDraft {
			return fail(errors.Join(ErrSavedSession, ErrSavedSessionTranscriptMissing))
		}
		s.Transcript = transcript.NewBuilder().Thread()
		return PreparedSavedSession{snapshot: s}, nil
	}
	stored := *state.Transcript
	s.StoredRevision = stored.Revision
	if stored.SessionID != id || stored.FormatVersion <= 0 || stored.FormatVersion > db.SessionTranscriptFormatVersion {
		return fail(errors.Join(ErrSavedSession, transcript.ErrInvalidCheckpoint))
	}
	records := savedTranscriptRecords(stored.Entries)
	checkpoint, strictErr := transcript.CheckpointFromRecords(stored.Revision, records)
	var thread transcript.Thread
	if strictErr == nil {
		thread, err = checkpoint.Restore()
		if err != nil {
			return fail(transcript.ErrInvalidCheckpoint)
		}
	} else {
		if exact {
			if errors.Is(strictErr, transcript.ErrCheckpointUnsettled) {
				return fail(errors.Join(rewind.ErrInvalid, transcript.ErrCheckpointUnsettled))
			}
			return fail(errors.Join(rewind.ErrInvalid, transcript.ErrInvalidCheckpoint))
		}
		thread, err = transcript.FromRecords(stored.Revision, records)
		if err != nil {
			return fail(transcript.ErrInvalidCheckpoint)
		}
	}
	if exact && s.ExactHead.Revision != stored.Revision {
		return fail(rewind.ErrInvalid)
	}
	if thread.IsEmpty() && (stored.Revision != 0 || !rec.HasDraft || (string(rec.ContextJSON) != "[]" && !exact)) {
		return fail(ErrSavedSession)
	}
	thread, _ = thread.RecoverInterrupted()
	s.Transcript = thread
	s.RecoveryNeeded = thread.Revision() > stored.Revision
	// The stored representation is untrusted and can be mutated after this call.
	s.Context = llm.CloneMessages(s.Context)
	if s.ExactHead != nil {
		head := *s.ExactHead
		head.Context = llm.CloneMessages(head.Context)
		s.ExactHead = &head
	}
	s.DraftAttachments = llm.CloneContentParts(s.DraftAttachments)
	return PreparedSavedSession{snapshot: s}, nil
}

func decodeSavedPlan(blob []byte, plan *code.Plan) bool {
	if len(blob) == 0 || string(blob) == "null" {
		return true
	}
	var decoded code.Plan
	if err := json.Unmarshal(blob, &decoded); err != nil {
		return false
	}
	*plan = decoded
	return true
}
