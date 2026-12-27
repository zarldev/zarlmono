package inference

// Operation identifies the host purpose of an inference invocation. It is
// metadata for accounting and observation, not model-facing content. Custom
// values remain valid for integrations that have a purpose outside the
// standard operation vocabulary.
type Operation string

const (
	// OperationRunner identifies the primary agent loop invocation.
	OperationRunner Operation = "runner"
	// OperationPlanner identifies delegated-agent planning.
	OperationPlanner Operation = "planner"
	// OperationJudge identifies an auxiliary judgment invocation.
	OperationJudge Operation = "judge"
	// OperationCompaction identifies history summarization.
	OperationCompaction Operation = "compaction"
)
