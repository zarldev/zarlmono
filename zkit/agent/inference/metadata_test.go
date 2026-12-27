package inference_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestObservationMetadataSnapshotIsBoundedAndOwned(t *testing.T) {
	observation := inference.Observation{
		Operation: inference.OperationPlanner,
		Provider:  "fixture",
		Model:     "planner-model",
		Member:    "planner",
		ParentID:  "parent",
		RootID:    "root",
		TaskID:    "child",
		Depth:     1,
		Usage:     &llm.Usage{PromptTokens: 4, CompletionTokens: 3, TotalTokens: 7},
		Duration:  12 * time.Millisecond,
		Outcome:   inference.StreamOutcomes.COMPLETED,
	}

	snapshot := observation.MetadataSnapshot()
	observation.Usage.TotalTokens = 99

	if snapshot.Operation != inference.OperationPlanner || snapshot.Provider != "fixture" || snapshot.Model != "planner-model" || snapshot.Member != "planner" {
		t.Fatalf("routing metadata = %+v", snapshot)
	}
	if snapshot.ParentID != taskscope.ID("parent") || snapshot.RootID != taskscope.ID("root") || snapshot.TaskID != taskscope.ID("child") || snapshot.Depth != 1 {
		t.Fatalf("lineage metadata = %+v", snapshot)
	}
	if !snapshot.UsageReported || snapshot.Usage.TotalTokens != 7 || snapshot.Outcome != inference.StreamOutcomes.COMPLETED {
		t.Fatalf("lifecycle/usage metadata = %+v", snapshot)
	}
}

func TestObservationMetadataSnapshotDistinguishesAbsentUsage(t *testing.T) {
	snapshot := (inference.Observation{}).MetadataSnapshot()
	if snapshot.UsageReported || snapshot.Usage != (llm.Usage{}) {
		t.Fatalf("absent usage = %+v", snapshot)
	}
}

func TestResponseObservationMetadataSnapshotProjectsValidity(t *testing.T) {
	observation := inference.ResponseObservation{Inference: inference.Observation{Operation: inference.OperationJudge}, Valid: true}
	snapshot := observation.MetadataSnapshot()
	if snapshot.Stage != inference.StageSemanticValidity || snapshot.Validity != inference.ValidityValid || snapshot.Operation != inference.OperationJudge {
		t.Fatalf("validity projection = %+v", snapshot)
	}
	observation.Valid = false
	snapshot = observation.MetadataSnapshot()
	if snapshot.Validity != inference.ValidityInvalid {
		t.Fatalf("invalid projection = %+v", snapshot)
	}
}
