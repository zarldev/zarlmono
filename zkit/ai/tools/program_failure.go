package tools

// ProgramFailure carries bounded, content-free measurements for a program
// failure. On a nested outcome the counts refer only to that call; on the
// outer outcome they cover the invocation, including failed inner calls.
type ProgramFailure struct {
	// Stage is invalid when no failure was observed.
	Stage ProgramFailureStage `json:"stage"`
	// AttemptedCalls counts invocations of the inner executor, excluding rejections.
	AttemptedCalls int `json:"attempted_calls"`
	// ReturnedCalls counts non-nil tool results, including unsuccessful ones.
	ReturnedCalls int `json:"returned_calls"`
	// SerializedBytes is the measured JSON size; zero means serialization did not complete or was not attempted.
	SerializedBytes int `json:"serialized_bytes,omitempty"`
	// LimitBytes is the configured byte limit for the diagnosed operation, if applicable.
	LimitBytes int `json:"limit_bytes,omitempty"`
	// ReceiptIssued reports only whether retention returned a nonempty recovery receipt.
	ReceiptIssued bool `json:"receipt_issued"`
}
