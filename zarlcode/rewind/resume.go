package rewind

import (
	"encoding/json"
	"reflect"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// ResumeState is the versioned exact head of a continuation branch. Revision
// binds it to the canonical transcript committed in the same transaction. It
// independently owns target policy; checkpoint eviction cannot break resume.
// Credentials and endpoints must never be added to this representation.
type ResumeState struct {
	Version             uint64              `json:"rewind_resume_version"`
	Revision            uint64              `json:"revision"`
	Context             []llm.Message       `json:"context"`
	Target              Target              `json:"target"`
	SettledTurnID       string              `json:"settled_turn_id"`
	EventWatermark      uint64              `json:"event_watermark"`
	PendingCheckpointID string              `json:"pending_checkpoint_id,omitempty"`
	InitialContinuation InitialContinuation `json:"initial_continuation,omitzero"`
}

// EncodeResume saves an exact branch head, without legacy context repair.
func EncodeResume(revision uint64, messages []llm.Message, target Target, settledTurnID string, eventWatermark uint64, initial InitialContinuation) ([]byte, error) {
	if messages == nil {
		messages = []llm.Message{}
	}
	state := ResumeState{Version: 1, Revision: revision, Context: messages, Target: target,
		SettledTurnID: settledTurnID, EventWatermark: eventWatermark, InitialContinuation: initial}
	return encodeHead(state)
}

// ClaimResume binds a recovery head to its immutable BEFORE checkpoint. The
// previous settled context stays recoverable, but is not a fresh submission
// source until a full settlement or an explicit recovery replaces this head.
func ClaimResume(data []byte, checkpointID string) ([]byte, error) {
	state, err := DecodeResume(data)
	if err != nil || checkpointID == "" || state.PendingCheckpointID != "" {
		return nil, ErrInvalid
	}
	state.PendingCheckpointID = checkpointID
	return encodeHead(state)
}

// WithTranscriptRevision pairs recovered controls with the existing head,
// without changing its settlement watermark or outstanding BEFORE claim.
func (state ResumeState) WithTranscriptRevision(revision uint64) ([]byte, error) {
	state.Revision = revision
	return encodeHead(state)
}

func encodeHead(state ResumeState) ([]byte, error) {
	messages, target := state.Context, state.Target
	if err := validateTargetContext(messages, target); err != nil {
		return nil, err
	}
	if !validResume(state) {
		return nil, ErrInvalid
	}
	if !validStrings(reflect.ValueOf(messages)) {
		return encodeByteResume(state)
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, ErrInvalid
	}
	return data, nil
}

// DecodeResume admits only the exact versioned branch representation. Errors
// exclude private context bytes; callers must not fall back to legacy repair.
func DecodeResume(data []byte) (ResumeState, error) {
	var header struct {
		Version uint64 `json:"rewind_resume_version"`
	}
	if json.Unmarshal(data, &header) != nil {
		return ResumeState{}, ErrInvalid
	}
	if header.Version == 2 {
		return decodeByteResume(data)
	}
	var state ResumeState
	if !strictJSON(data, &state) || !validResume(state) {
		return ResumeState{}, ErrInvalid
	}
	return state, nil
}

func validResume(state ResumeState) bool {
	metadata := state
	metadata.Context = nil
	return (state.Version == 1 || state.Version == 2) && validStrings(reflect.ValueOf(metadata)) && state.Context != nil && state.Target.Provider != "" &&
		state.Target.Model != "" && state.Target.Window >= 0 && state.Target.Reserve >= 0 &&
		validBoundary(state.Revision, len(state.Context) == 0, state.SettledTurnID, state.EventWatermark, state.InitialContinuation) &&
		validTargetCache(state.Target) && validateTargetContext(state.Context, state.Target) == nil
}
