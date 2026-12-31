package engine_test

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// Workspace and session come from the fixture, not from tool arguments.
// Task IDs scope attempt ordinals; execution IDs, not provider call IDs,
// correlate starts, settlements and the exact parent program.
type recoveryScope struct{ workspace, session string }
type recoveryTask struct {
	recoveryScope
	id taskscope.ID
}
type recoveryExecution struct {
	recoveryTask
	id string
}

type recoveryTool struct {
	id, parent, name, signature string
	fixturePath                 bool
	settled, success            bool
	kind                        tools.Kind
	failure                     tools.ProgramFailure
	duration                    time.Duration
	excerptBytes                *int
}

type recoveryAttempt struct {
	task recoveryTask
	id   int
}

type recoverySink struct {
	runner.NopSink
	scope recoveryScope
	t     *testing.T
	mu    sync.Mutex
	order []recoveryExecution
	tools map[recoveryExecution]recoveryTool
	usage map[recoveryAttempt]*llm.Usage
	ended map[recoveryTask]runner.ConversationEnded
}

func newRecoverySink(t *testing.T, scope recoveryScope) *recoverySink {
	return &recoverySink{t: t, scope: scope, tools: make(map[recoveryExecution]recoveryTool),
		usage: make(map[recoveryAttempt]*llm.Usage), ended: make(map[recoveryTask]runner.ConversationEnded)}
}

func (*recoverySink) DiffEvent(diffrecorder.DiffEvent) {}
func (*recoverySink) PlanUpdated(string, code.Plan)    {}

func (s *recoverySink) OnToolStarted(_ context.Context, e runner.ToolStarted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := recoveryExecution{recoveryTask{s.scope, e.TaskID}, e.ExecutionID}
	if _, exists := s.tools[key]; exists || e.ExecutionID == "" || e.TaskID == "" {
		s.t.Error("missing or duplicate tool identity")
		return
	}
	path, _ := e.Parameters["path"].(string)
	s.order = append(s.order, key)
	s.tools[key] = recoveryTool{id: e.ExecutionID, parent: e.ParentExecutionID, name: e.ToolName,
		signature: e.ReadSignature, fixturePath: path == recoveryFilename}
}

func (s *recoverySink) OnToolCompleted(_ context.Context, e runner.ToolCompleted) {
	s.settle(e.TaskID, e.ExecutionID, e.ParentExecutionID, recoveryTool{success: true, duration: e.Duration})
}

func (s *recoverySink) OnToolFailed(_ context.Context, e runner.ToolFailed) {
	result := recoveryTool{kind: e.Kind, failure: e.ProgramFailure, duration: e.Duration}
	if e.ToolName == "edit" && e.Kind == tools.Kinds.STALE {
		if err, ok := errors.AsType[*tools.Error](e.Err); ok && err.Reason != "" {
			// Only count the rendered LINE:HASH|text rows (including their LF
			// separators), not the advisory, header, or outer error wrapper.
			// A visible typed reason with no rows is measured zero; no reason is unknown.
			n := 0
			for i, row := range recoveryAnchorRow.FindAllString(err.Reason, -1) {
				if i > 0 {
					n++
				}
				n += len(row)
			}
			result.excerptBytes = &n
		}
	}
	s.settle(e.TaskID, e.ExecutionID, e.ParentExecutionID, result)
}

func (s *recoverySink) settle(task taskscope.ID, id, parent string, result recoveryTool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := recoveryExecution{recoveryTask{s.scope, task}, id}
	start, ok := s.tools[key]
	if !ok || start.settled || start.parent != parent {
		s.t.Error("unmatched or duplicate tool settlement")
		return
	}
	result.id, result.parent, result.name = start.id, start.parent, start.name
	result.fixturePath, result.signature, result.settled = start.fixturePath, start.signature, true
	s.tools[key] = result
}

func (s *recoverySink) OnProviderAttemptSettled(_ context.Context, e runner.ProviderAttemptSettled) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := recoveryAttempt{recoveryTask{s.scope, e.TaskID}, e.Attempt}
	if _, exists := s.usage[key]; exists || e.Attempt < 1 || e.TaskID == "" {
		s.t.Error("missing or duplicate model request identity")
		return
	}
	s.usage[key] = e.Usage // attempt event owns this snapshot; nil is unreported
}

func (s *recoverySink) OnConversationEnded(_ context.Context, e runner.ConversationEnded) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := recoveryTask{s.scope, e.TaskID}
	if _, exists := s.ended[key]; exists || e.TaskID == "" {
		s.t.Error("missing or duplicate task settlement")
		return
	}
	// Retain only fields needed for the report, not messages, errors or usage totals.
	s.ended[key] = runner.ConversationEnded{Reason: e.Reason, Duration: e.Duration}
}

var recoveryAnchorRow = regexp.MustCompile(`(?m)^([1-9][0-9]*):([A-Za-z0-9+/]{3,4})\|[^\r\n]*`)

func recoveryAnchor(text string, line int) string {
	for _, row := range recoveryAnchorRow.FindAllStringSubmatch(text, -1) {
		if row[1] == strconv.Itoa(line) {
			return row[2]
		}
	}
	return ""
}

// Report one fully drained task. Costs for overlapping nested and outer
// executions are kept separate; neither is a substitute for elapsed wall time.
func (s *recoverySink) report(task recoveryTask) recoveryReport {
	r := recoveryReport{ProgramFailures: []recoveryProgramFailure{}, ExcerptBytes: []*int{}}
	if end, ok := s.ended[task]; ok {
		r.WallNS = new(end.Duration.Nanoseconds())
		r.Completed = end.Reason == runner.TerminalCompleted
	}
	for key, usage := range s.usage {
		if key.task != task {
			continue
		}
		r.Requests++
		if usage != nil {
			r.UsageReported++
			if r.ReportedInput == nil {
				r.ReportedInput, r.ReportedOutput = new(int), new(int)
			}
			*r.ReportedInput += usage.PromptTokens
			*r.ReportedOutput += usage.CompletionTokens
		}
	}

	// Match catalogue read signatures across distinct programs, using earlier
	// successful reads in failed programs as the reference. This measures
	// repeated requests, not equal results or cache hits. The scripted fixture
	// dispatches programs serially and doesn't mutate between repeated reads.
	priorFailedRead := make(map[string]string)
	pending, reread := false, false
	for _, key := range s.order {
		if key.recoveryTask != task {
			continue
		}
		call := s.tools[key]
		if !call.settled {
			s.t.Error("tool start without settlement")
			continue
		}
		if call.parent == "" {
			r.OuterToolNS += call.duration.Nanoseconds()
			if call.name == "program" && !call.success {
				f := recoveryProgramFailure{Stage: "unknown"}
				if call.failure.Stage.IsValid() {
					f.Stage = call.failure.Stage.String()
					f.Attempted = new(call.failure.AttemptedCalls)
					f.Returned = new(call.failure.ReturnedCalls)
				}
				if r.WallNS != nil { // a drained live trace can observe zero successes
					succeeded := 0
					for childKey, child := range s.tools {
						if childKey.recoveryTask == task && child.parent == call.id && child.success {
							succeeded++
						}
					}
					f.Succeeded = &succeeded
				}
				r.ProgramFailures = append(r.ProgramFailures, f)
			}
		} else {
			r.NestedToolNS += call.duration.Nanoseconds()
			parent := s.tools[recoveryExecution{task, call.parent}]
			if call.name == "read" && call.signature != "" && parent.settled && parent.name == "program" {
				previous, found := priorFailedRead[call.signature]
				if found && previous != call.parent {
					r.RepeatedReadRequests++
					if call.success {
						r.RepeatedSuccessfulReads++
					}
				}
				if !found && call.success && !parent.success {
					priorFailedRead[call.signature] = call.parent
				}
			}
		}
		if !call.fixturePath {
			continue
		}
		switch {
		case call.name == "edit" && call.kind == tools.Kinds.STALE:
			r.StaleRejections++
			r.ExcerptBytes = append(r.ExcerptBytes, call.excerptBytes)
			if pending {
				r.RepeatedRejections++
			} else {
				pending = true
			}
		case pending && call.name == "read" && call.success:
			reread = true
		case pending && call.name == "edit" && call.success:
			if reread {
				r.RereadRecoveries++
			} else {
				r.DirectRecoveries++
			}
			pending, reread = false, false
		}
	}
	return r
}

type recoveryReport struct {
	ProgramFailures         []recoveryProgramFailure `json:"program_failures"`
	RepeatedReadRequests    int                      `json:"repeated_read_requests"`
	RepeatedSuccessfulReads int                      `json:"repeated_successful_reads"`
	StaleRejections         int                      `json:"stale_rejections"`
	RepeatedRejections      int                      `json:"repeated_rejections"`
	DirectRecoveries        int                      `json:"direct_recoveries"`
	RereadRecoveries        int                      `json:"reread_recoveries"`
	ExcerptBytes            []*int                   `json:"stale_excerpt_bytes_each"`
	Requests                int                      `json:"model_requests"`
	UsageReported           int                      `json:"requests_with_usage"`
	ReportedInput           *int                     `json:"reported_input_tokens"`
	ReportedOutput          *int                     `json:"reported_output_tokens"`
	OuterToolNS             int64                    `json:"outer_tool_ns"`
	NestedToolNS            int64                    `json:"nested_tool_ns"`
	WallNS                  *int64                   `json:"task_wall_ns"`
	Completed               bool                     `json:"task_completed"`
	Correct                 bool                     `json:"result_correct"`
}

type recoveryProgramFailure struct {
	Stage     string `json:"stage"`
	Attempted *int   `json:"nested_attempted"`
	Returned  *int   `json:"nested_returned"`
	Succeeded *int   `json:"nested_succeeded"`
}
