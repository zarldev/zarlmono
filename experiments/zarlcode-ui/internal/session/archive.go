package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
)

// ErrRenameBusy means the active turn has not settled, including cancellation drain.
var ErrRenameBusy = errors.New("cannot rename a busy session")

// The canonical recorder, not the clipped view, supplies persistence records.
// A resumed source can be explicitly renamed but never receives desktop turns.
type archive struct {
	thread   transcript.Thread
	record   db.SessionRecord
	version  db.SessionContentVersion
	revision uint64
	source   resumeSource
}

type resumeSource struct {
	id, workspace string
	label         db.SessionLabel
}

// Rename sets a manual name on an idle, open thread. Call it on the UI thread
// with the thread's Launch and the UI-validated name. An unsaved thread keeps
// the name until its first save. A resumed thread without a saved continuation
// renames its source metadata, not its transcript.
//
// Rename returns ErrRenameBusy until the active turn has settled. A storage
// conflict leaves the local name and version unchanged and wraps either
// db.ErrCheckpointConflict (owned save) or db.ErrSessionMetadataConflict
// (resumed source). Without a caller deadline, storage gets a two-second timeout.
func (t *Thread) Rename(ctx context.Context, setup Launch, name string) error {
	if t.Busy() {
		return ErrRenameBusy
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if t.host == nil {
		t.host = newRuntime()
	}
	a := &t.host.archive
	if a.revision != 0 || a.source.id != "" {
		if setup.Store == nil {
			return fmt.Errorf("rename saved session: %w", db.ErrSessionStorageUnavailable)
		}
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
		}
		if a.revision != 0 {
			version, err := setup.Store.RenameSessionVersioned(ctx, a.record.ID, name, a.version)
			if err != nil {
				return fmt.Errorf("rename saved session: %w", err)
			}
			a.version = version
		} else {
			source := &a.source
			if err := setup.Store.RenameSessionIfUnchanged(ctx, source.workspace, source.id, source.label, name); err != nil {
				return fmt.Errorf("rename resumed source: %w", err)
			}
			source.label = db.SessionLabel{Text: name, Manual: true}
		}
	}
	a.record.Label, a.record.LabelManual = name, true
	return nil
}

func (r *runtime) recordTurn(prompt string, attachments []transcript.Attachment) {
	r.TurnRecorder = engine.NewTurnRecorder(r.thread, transcript.UserSubmitted{Text: prompt, Attachments: attachments})
	if r.record.ID == "" {
		r.record.ID = uuid.NewString()
		r.record.CreatedAt = time.Now()
		if r.record.Label == "" {
			r.record.Label = shortTitle(prompt)
		}
	}
}
func shortTitle(text string) string {
	title := []rune(strings.Join(strings.Fields(text), " "))
	if len(title) > 72 {
		return string(title[:71]) + "…"
	}
	return string(title)
}
func (r *runtime) save(ctx context.Context, store *db.Store) error {
	thread, _, err := r.TurnRecorder.Snapshot()
	if err != nil {
		return fmt.Errorf("record conversation: %w", err)
	}
	r.thread = thread
	if store == nil || thread.IsEmpty() {
		return nil
	}
	record := r.record
	target := r.live.RunTarget()
	record.Workspace = r.ws.Root()
	record.Provider = target.Spec.Name
	record.Model = target.Model
	record.MessageCount = thread.MessageCount()
	record.LastUsageJSON, err = r.meter.encode()
	if err != nil {
		return fmt.Errorf("encode session usage: %w", err)
	}
	record.ContextJSON, err = rewind.EncodeLegacyContext(r.live.ContextSnapshot())
	if err != nil {
		return err
	}
	record.MCPActivationsJSON, err = r.live.MCPActivations().Encode()
	if err != nil {
		return err
	}
	diffs := make(map[string]string)
	for _, entry := range thread.Entries() {
		if entry.Kind == transcript.EntryKinds.ENTRYDIFF && entry.Payload.Path != "" {
			diffs[entry.Payload.Path] = entry.Payload.Diff
		}
		if entry.Kind == transcript.EntryKinds.ENTRYPLAN {
			record.PlanJSON, err = json.Marshal(entry.Payload.Plan)
			if err != nil {
				return err
			}
			record.PlanTotalCount = len(entry.Payload.Plan.Steps)
			record.PlanCompletedCount = 0
			for _, step := range entry.Payload.Plan.Steps {
				if step.Status.String() == "completed" {
					record.PlanCompletedCount++
				}
			}
		}
	}
	record.ChangedFileCount = len(diffs)
	record.DiffBodiesJSON, err = json.Marshal(diffs)
	if err != nil {
		return fmt.Errorf("encode recorded diffs: %w", err)
	}
	update, err := engine.TranscriptUpdate(record, r.revision, thread)
	if err != nil {
		return err
	}
	version, err := store.CommitCompletedTurnVersioned(ctx, record, update, r.version)
	if err != nil {
		return err
	}
	r.version = version
	r.revision = thread.Revision()
	r.record = record
	return nil
}

// Resume validates a workspace-scoped session and opens it without issuing a
// model request, changing the terminal's active session, or editing the source.
func Resume(ctx context.Context, setup Launch, id string) (Thread, string, error) {
	state, err := setup.Store.GetSessionResumeState(ctx, id)
	if err != nil {
		return Thread{}, "", err
	}
	prepared, err := engine.PrepareSavedSession(state, id, setup.Root)
	if err != nil {
		return Thread{}, "", err
	}
	snap := prepared.Snapshot()
	if !snap.DraftAvailable || len(snap.DraftAttachments) > 0 {
		return Thread{}, "", errors.New("draft requires the terminal client")
	}
	if snap.ExactHead != nil && (snap.RecoveryNeeded || snap.ExactHead.PendingCheckpointID != "") {
		return Thread{}, "", errors.New("session requires recovery")
	}
	r := newRuntime()
	r.thread = snap.Transcript
	r.TurnRecorder = engine.NewTurnRecorder(snap.Transcript, transcript.UserSubmitted{})
	r.source = resumeSource{
		id: state.Session.ID, workspace: state.Session.Workspace,
		label: db.SessionLabel{Text: state.Session.Label, Manual: state.Session.LabelManual},
	}
	r.record.Label = shortTitle(state.Session.Label)
	r.record.LabelManual = state.Session.LabelManual && r.record.Label != ""
	if err := r.open(ctx, setup); err != nil {
		return Thread{}, "", err
	}
	if err := r.restore(snap); err != nil {
		close(r.closed)
		r.close()
		return Thread{}, "", err
	}
	t := Thread{host: r, live: r.live}
	t.usage.Window = r.live.RunTarget().Window
	r.meter.restore(&t.usage, state.Session.LastUsageJSON, state.Session.MessageCount > 0 || len(snap.Context) > 0 || !snap.Transcript.IsEmpty())
	t.restoreHistory(snap.Transcript.Entries())
	t.interruptOpenCalls()
	if !snap.Plan.IsEmpty() {
		t.project(formatPlan(snap.Plan))
	}
	return t, snap.DraftText, nil
}

func (r *runtime) restore(s engine.SavedSessionSnapshot) error {
	slot, err := r.live.ReserveRuntime()
	if err != nil {
		return err
	}
	defer slot.Release()
	if s.ExactHead == nil {
		return slot.RestoreSessionContext(s.Context, s.MCPActivations)
	}
	saved := s.ExactHead.Target
	target := r.live.RunTarget()
	if saved.Provider != target.Spec.Name || saved.Model != target.Model {
		return rewind.ErrTarget
	}
	target.Window, target.Reserve, target.Plan = saved.Window, saved.Reserve, saved.PlanMode
	if err := slot.ValidateRestoreTarget(saved, target); err != nil {
		return err
	}
	return slot.RestoreSessionConversation(s.Context, saved, s.Plan, target, s.MCPActivations)
}

func (t *Thread) restoreEntry(e transcript.Entry) {
	p := e.Payload
	switch e.Kind {
	case transcript.EntryKinds.ENTRYUSERMESSAGE, transcript.EntryKinds.ENTRYQUEUEDUSER:
		imageCount := 0
		for _, attachment := range p.Attachments {
			if strings.HasPrefix(attachment.MIMEType, "image/") {
				imageCount++
			}
		}
		t.appendUser(p.Text, imageCount)
	case transcript.EntryKinds.ENTRYTOOLCALL:
		key := executionKey(e.TurnID, p.ExecutionID, p.ToolID)
		t.project(Call{TaskID: e.TurnID, Key: key, Name: p.ToolName, Parent: executionKey(e.TurnID, p.ParentExecutionID, p.ParentToolID), Hint: p.Argument, Input: displayText(p.ToolInput)})
		failed := ""
		if p.ToolState == transcript.ToolFailed || p.ToolState == transcript.ToolInterrupted {
			failed = string(p.ToolState) + " " + p.FailureKind
		}
		result := finish{key: key, output: displayText(p.ToolOutputPreview), failure: failed, duration: time.Duration(p.DurationMS) * time.Millisecond}
		if p.ToolName == string(engine.ToolNameImageGenerate) && p.ToolState == transcript.ToolSucceeded {
			// The recorder retains the file-create effect even when the tool
			// output was truncated or not recorded at all.
			if path, ok := strings.CutPrefix(p.Effect, "created "); ok {
				result.created = path
			} else if p.Effect == "" {
				var image engine.ImageGenerationResult
				if json.Unmarshal([]byte(p.ToolOutputPreview), &image) == nil && image.MIMEType == "image/png" {
					result.created = image.Path
				}
			}
		}
		t.project(result)
	case transcript.EntryKinds.ENTRYPLAN:
		t.project(formatPlan(code.Plan(p.Plan)))
	case transcript.EntryKinds.ENTRYNOTICE:
		t.history = append(t.history, message{"session", p.Text})
	}
}
