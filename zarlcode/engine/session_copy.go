package engine

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

// SessionCopy contains the committed identity and presentation state for a
// conversation copied into the current runtime. The caller owns the draft.
type SessionCopy struct {
	ID               string
	Label            string
	LabelManual      bool
	CreatedAt        time.Time
	Transcript       transcript.Thread
	DraftText        string
	DraftAttachments []llm.ContentPart
	ContentVersion   db.SessionContentVersion
}

// CopySessionHere activates a snapshot of the selected foreign conversation
// under the current workspace and provider. Recovery is staged only in the copy;
// the original session, its active pointer and its checkpoints are never written.
func (r *RuntimeReservation) CopySessionHere(ctx context.Context, settings *Settings, id, source string) (SessionCopy, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active || r.dispatchOnly {
		return SessionCopy{}, ErrRuntimeBusy
	}
	root := settings.WorkspaceRoot()
	if source == "" || root == "" || source == root || root != r.owner.ws.Root() {
		return SessionCopy{}, ErrSavedSessionWorkspace
	}
	state, err := settings.Store.GetSessionResumeState(ctx, id)
	if err != nil {
		return SessionCopy{}, err
	}
	prepared, err := PrepareSavedSession(state, id, source)
	if err != nil {
		return SessionCopy{}, err
	}
	s := prepared.snapshot
	if !s.DraftAvailable {
		return SessionCopy{}, errors.New("cannot copy a damaged draft")
	}
	if s.TranscriptPresent {
		controls, err := ReadRequestControls(ctx, settings.Store, id)
		if err != nil {
			return SessionCopy{}, err
		}
		s.Transcript, err = transcript.ReconcileControls(s.Transcript, controls)
		if err != nil {
			return SessionCopy{}, err
		}
	}

	// Only portable history travels. Plans, diffs, MCP selections, accounting,
	// branch provenance and pins belong to the original session.
	target := r.owner.RunTarget()
	contextJSON := state.Session.ContextJSON
	if s.ExactHead != nil {
		// The source head owns its target, watermark and branch ID. Retain
		// only messages that the destination model can replay without loss.
		if err := validateResponsesReplay(s.Context, target); err != nil {
			return SessionCopy{}, err
		}
		contextJSON, err = rewind.EncodeLegacyContext(s.Context)
		if err != nil {
			return SessionCopy{}, err
		}
	}
	record := db.SessionRecord{
		ID: uuid.NewString(), Workspace: root, CreatedAt: time.Now(),
		Label: state.Session.Label, LabelManual: state.Session.LabelManual,
		Provider: target.Spec.Name, Model: target.Model,
		ContextJSON: contextJSON, PendingJSON: state.Session.PendingJSON,
		MessageCount: s.Transcript.MessageCount(),
	}
	update, err := TranscriptUpdate(record, 0, s.Transcript)
	if err != nil {
		return SessionCopy{}, err
	}
	var version db.SessionContentVersion
	err = r.restoreOrdinarySession(s.Context, MCPActivations{}, nil, func() error {
		// Expect absence. Row, transcript, active pointer and version are one
		// transaction, after route validation and before live publication.
		var commitErr error
		version, commitErr = settings.Store.CommitCompletedTurnVersioned(ctx, record, update, db.SessionContentVersion{})
		return commitErr
	})
	if err != nil {
		return SessionCopy{}, err
	}
	return SessionCopy{
		ID: record.ID, Label: record.Label, LabelManual: record.LabelManual, CreatedAt: record.CreatedAt,
		Transcript: s.Transcript, DraftText: s.DraftText, DraftAttachments: s.DraftAttachments, ContentVersion: version,
	}, nil
}
