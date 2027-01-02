package runner_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestProgramFailureSummary(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		stage        tools.ProgramFailureStage
		parent, want string
		attempted    int
		skipped      bool
	}{
		{name: "parse", stage: tools.ProgramFailureStages.PARSE, want: "Program failed during parse"},
		{name: "validation", stage: tools.ProgramFailureStages.CALLVALIDATION, want: "during call validation"},
		{name: "dispatch", stage: tools.ProgramFailureStages.DISPATCH, parent: "outer", attempted: 1, want: "Nested call failed during dispatch"},
		{name: "queued at deadline", stage: tools.ProgramFailureStages.DISPATCH, parent: "outer", skipped: true, want: "Nested call skipped during dispatch"},
		{name: "rejected batch", stage: tools.ProgramFailureStages.CALLVALIDATION, parent: "outer", skipped: true, want: "Nested call skipped during call validation"},
		{name: "conversion", stage: tools.ProgramFailureStages.NESTEDRESULTCONVERSION, parent: "outer", want: "Nested call failed during nested result conversion"},
		{name: "evaluation", stage: tools.ProgramFailureStages.SCRIPTEVALUATION, want: "during script evaluation"},
		{name: "emit", stage: tools.ProgramFailureStages.EMIT, want: "during emit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := runner.ToolFailed{ParentExecutionID: tc.parent, RawOutput: "private value", Error: "private error", ProgramFailure: tools.ProgramFailure{Stage: tc.stage, AttemptedCalls: tc.attempted}}
			if e.NestedCallSkipped() != tc.skipped {
				t.Fatalf("skipped = %t, want %t", e.NestedCallSkipped(), tc.skipped)
			}
			got := e.ProgramFailureSummary()
			if !strings.Contains(got, tc.want) || strings.Contains(got, "private") || strings.Contains(got, "bytes") || strings.Contains(got, "receipt") {
				t.Fatalf("diagnosis: %q", got)
			}
			e.ProgramFailure = tools.ProgramFailure{}
			if e.ProgramFailureSummary() != "" || e.NestedCallSkipped() {
				t.Fatal("invented a diagnosis when measurements were unavailable")
			}
		})
	}
}

func TestProgramFailureRecoveryAdvice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want, forbidden string
		issued                bool
	}{
		{name: "retained", issued: true, want: "program_output_read", forbidden: "Emit a smaller"},
		{name: "unretained", want: "Emit a smaller", forbidden: "program_output_read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := runner.ToolFailed{ProgramFailure: tools.ProgramFailure{Stage: tools.ProgramFailureStages.EMIT, SerializedBytes: 65537, LimitBytes: 65536, ReceiptIssued: tc.issued}}
			got := e.ProgramFailureSummary()
			if !strings.Contains(got, tc.want) || strings.Contains(got, tc.forbidden) || !strings.Contains(got, "65537 bytes") || !strings.Contains(got, "65536 bytes") {
				t.Fatalf("overflow advice: %q", got)
			}
		})
	}
}
