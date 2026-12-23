package inference

import (
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// LifecycleStage identifies the bounded phase represented by an operator projection.
type LifecycleStage uint8

const (
	// StageObservation identifies transport evidence after an invocation attempt.
	StageObservation LifecycleStage = iota
	// StageSemanticValidity identifies post-transport validity assessment.
	StageSemanticValidity
)

// SemanticValidity records whether post-transport evidence met its semantic contract.
type SemanticValidity uint8

const (
	ValidityUnknown SemanticValidity = iota
	ValidityValid
	ValidityInvalid
)

// InferenceMetadataSnapshot is a bounded operator-facing projection of one
// model invocation. It contains host-owned lineage, routing labels, lifecycle,
// and usage metadata, but never prompt contents, tool arguments, provider
// credentials, or host policy internals.
type InferenceMetadataSnapshot struct {
	Stage         LifecycleStage
	Validity      SemanticValidity
	Operation     Operation
	Provider      string
	Model         string
	Member        string
	ParentID      taskscope.ID
	RootID        taskscope.ID
	TaskID        taskscope.ID
	Depth         int
	Usage         llm.Usage
	UsageReported bool
	Duration      time.Duration
	Outcome       StreamOutcome
}

// MetadataSnapshot returns an owned, redacted projection suitable for
// inspection or audit transport. It does not retain pointers from the
// observation. The result represents transport observation, not semantic validity.
func (o Observation) MetadataSnapshot() InferenceMetadataSnapshot {
	var usage llm.Usage
	if o.Usage != nil {
		usage = *o.Usage
	}
	return InferenceMetadataSnapshot{
		Stage:         StageObservation,
		Validity:      ValidityUnknown,
		Operation:     o.Operation,
		Provider:      o.Provider,
		Model:         o.Model,
		Member:        o.Member,
		ParentID:      o.ParentID,
		RootID:        o.RootID,
		TaskID:        o.TaskID,
		Depth:         o.Depth,
		Usage:         usage,
		UsageReported: o.Usage != nil,
		Duration:      o.Duration,
		Outcome:       o.Outcome,
	}
}

// MetadataSnapshot returns an owned projection including post-transport semantic validity.
func (o ResponseObservation) MetadataSnapshot() InferenceMetadataSnapshot {
	snapshot := o.Inference.MetadataSnapshot()
	snapshot.Stage = StageSemanticValidity
	if o.Valid {
		snapshot.Validity = ValidityValid
	} else {
		snapshot.Validity = ValidityInvalid
	}
	return snapshot
}
