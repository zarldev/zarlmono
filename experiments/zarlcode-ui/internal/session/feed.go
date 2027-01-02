package session

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// A feed only projects engine callbacks. It neither registers nor dispatches tools.
type feed struct {
	*engine.TurnRecorder
	meter     usageMeter
	events    chan update
	closed    chan struct{}
	answerMu  sync.Mutex
	answers   map[string][]byte
	previewMu sync.Mutex
	pending   map[string]string
}

var _ engine.LiveSink = (*feed)(nil)

type update struct {
	text      string
	block     message
	mode      *engine.ModeChanged
	rootID    string
	reason    runner.TerminalReason
	hint      string
	duration  time.Duration
	window    int
	rateLimit string
	ready     *engine.LiveRunner
	activity  any // immutable presentation event, never an executable call
}

type message struct{ speaker, text string }

func (s *feed) emit(e update) {
	select {
	case s.events <- e:
	case <-s.closed:
	}
}

func (s *feed) projectRuntime(event platformruntime.Event) {
	event.At = time.Now()
	s.emit(update{activity: event})
}

// Delegation reports direct children and pending launches of the current or
// most recently settled turn, without taking a full runtime snapshot.
func (t *Thread) Delegation() platformruntime.Delegation {
	if t.projection == nil || (!t.Busy() && t.failure != nil && t.lastDuration == 0) {
		// A harness startup failure has no terminal runtime event of its own.
		return platformruntime.Delegation{}
	}
	return t.projection.Delegation(t.RunningSince())
}

func (s *feed) OnConversationStarted(ctx context.Context, e runner.ConversationStarted) {
	s.TurnRecorder.OnConversationStarted(ctx, e)
	s.meter.start(e)
	if e.Depth == 0 {
		s.emitUsage(usageUpdate{kind: usageStart})
	}
	s.projectRuntime(platformruntime.Event{
		Kind: platformruntime.EventAgentStarted, TaskID: string(e.TaskID), AgentID: string(e.TaskID), Root: e.Depth == 0,
		ParentInvocationID: e.ParentExecutionID, Name: displayText(e.AgentName), Provider: displayText(e.Provider), Model: displayText(e.Model),
		Status: "running", Summary: displayText(e.Prompt),
	})
}

func (s *feed) OnContent(ctx context.Context, e runner.Content) {
	s.TurnRecorder.OnContent(ctx, e)
	// Keep only visible answer text, never reasoning or raw provider errors.
	// Child streams may interleave. Do not enqueue a UI event per child token.
	s.answerMu.Lock()
	if s.answers == nil {
		s.answers = make(map[string][]byte)
	}
	id := string(e.TaskID)
	buf := s.answers[id]
	if len(buf) < resultLimit+1 {
		s.answers[id] = append(buf, e.Delta[:min(len(e.Delta), resultLimit+1-len(buf))]...)
	}
	s.answerMu.Unlock()
	if e.Depth == 0 {
		s.emit(update{text: e.Delta})
	}
}

// Only show classified facts. Provider response bodies may contain secrets.
func terminalHint(e runner.ConversationEnded) string {
	switch {
	case e.Reason == runner.TerminalCompleted:
		return ""
	case e.Reason == runner.TerminalMaxIterations:
		return "iteration limit reached · review progress before continuing"
	case e.Cause == runner.TerminalCauseStreamIdle:
		return "provider stream went idle · review partial output before retrying"
	case e.Cause == runner.TerminalCauseIterationTimeout:
		return "iteration timed out · review partial work before retrying"
	case e.RateLimit != nil && e.RateLimit.Permanent:
		return "provider quota exhausted · check billing or choose another model"
	case e.RateLimit != nil && e.RateLimit.RetryAfter > 0:
		return "provider rate limited · retry after " + platformruntime.FormatDuration(e.RateLimit.RetryAfter)
	case e.RateLimit != nil:
		return "provider rate limited · try again later"
	default:
		return ""
	}
}

func (s *feed) OnConversationEnded(ctx context.Context, e runner.ConversationEnded) {
	s.TurnRecorder.OnConversationEnded(ctx, e)
	s.meter.finish(e)
	id := string(e.TaskID)
	s.answerMu.Lock()
	answer := s.answers[id]
	delete(s.answers, id)
	s.answerMu.Unlock()
	evidence := platformruntime.Evidence{Iterations: e.Iterations, Result: resultPreview(string(answer))}
	if usage := e.TotalUsage; usage != nil {
		evidence.UsageReported = true
		evidence.Tokens = usage.TotalTokens
		evidence.InputTokens = usage.PromptTokens
		evidence.OutputTokens = usage.CompletionTokens
		evidence.CachedTokens = usage.CachedTokens
	}
	if e.Depth == 0 {
		s.emit(update{rootID: id, reason: e.Reason, hint: terminalHint(e), duration: e.Duration, rateLimit: rateLimitNotice(e.RateLimit)})
	}
	s.projectRuntime(platformruntime.Event{
		Kind: platformruntime.EventAgentFinished, TaskID: string(e.TaskID), AgentID: string(e.TaskID),
		Status: string(e.Reason), Duration: e.Duration, Evidence: evidence,
	})
}
func (s *feed) OnToolStarted(ctx context.Context, e runner.ToolStarted) {
	s.TurnRecorder.OnToolStarted(ctx, e)
	s.meter.mu.Lock()
	s.meter.snapshot.ToolCalls++
	s.meter.mu.Unlock()
	// A pre-tool progress message is not the final answer.
	s.answerMu.Lock()
	delete(s.answers, string(e.TaskID))
	s.answerMu.Unlock()
	hint, input := transcript.ToolCallInput(e.ToolName, e.Parameters, e.RawArguments)
	s.projectRuntime(platformruntime.Event{
		Kind: platformruntime.EventToolStarted, TaskID: string(e.TaskID),
		InvocationID: string(e.ExecutionID), CapabilityID: e.ToolName, Status: "running", Spawn: e.ToolName == string(spawn.ToolNameAgentSpawn),
	})
	call := Call{
		TaskID: string(e.TaskID), Key: executionKey(string(e.TaskID), e.ExecutionID, e.ToolID),
		Parent: executionKey(string(e.TaskID), e.ParentExecutionID, e.ParentToolID),
		Name:   e.ToolName, Hint: hint, Input: bounded(input), Depth: e.Depth,
	}
	if classifyActivity(e.ToolName) == ActivityEdit {
		path, _ := e.Parameters["path"].(string)
		call.target = editTarget{task: string(e.TaskID), path: path}
	}
	if e.ToolName == string(engine.ToolNameLoadSkill) {
		name, _ := e.Parameters["name"].(string)
		call.Hint = profileText(name, 96)
	}
	s.emit(update{activity: call})
}

func (s *feed) OnToolOutput(ctx context.Context, e runner.ToolOutputProgress) {
	s.TurnRecorder.OnToolOutput(ctx, e)
	if e.ExecutionID == "" {
		return
	}
	// One notification per pending execution. The queue is bounded and
	// progress never backpressures a tool or displaces its final result.
	if !s.previewMu.TryLock() {
		return
	}
	defer s.previewMu.Unlock()
	key := executionKey(string(e.TaskID), e.ExecutionID, e.ToolID)
	if s.pending == nil {
		s.pending = make(map[string]string)
	}
	if _, ok := s.pending[key]; ok {
		s.pending[key] = e.Text
		return
	}
	select {
	case s.events <- update{activity: preview{key: key}}:
		s.pending[key] = e.Text
	default:
	}
}

func (s *feed) takePreview(key string) string {
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	text := s.pending[key]
	delete(s.pending, key)
	return text
}

func (s *feed) OnToolCompleted(ctx context.Context, e runner.ToolCompleted) {
	s.TurnRecorder.OnToolCompleted(ctx, e)
	s.projectRuntime(platformruntime.Event{
		Kind: platformruntime.EventToolFinished, TaskID: string(e.TaskID), InvocationID: string(e.ExecutionID),
		CapabilityID: e.ToolName, Status: "completed", Duration: e.Duration.Round(time.Millisecond),
	})
	s.finish(finish{key: executionKey(string(e.TaskID), e.ExecutionID, e.ToolID), output: displayText(e.FormattedResult), duration: e.Duration.Round(time.Millisecond)}, e.Effects)
}
func (s *feed) OnToolFailed(ctx context.Context, e runner.ToolFailed) {
	s.TurnRecorder.OnToolFailed(ctx, e)
	event := finish{
		key:      executionKey(string(e.TaskID), e.ExecutionID, e.ToolID),
		output:   displayText(e.RawOutput),
		failure:  displayText(e.Kind.String() + ": " + e.Error),
		duration: e.Duration.Round(time.Millisecond),
	}
	// The pinned standalone runner predates these measurements. Never
	// reconstruct them by parsing the error text or counting child rows.
	if diagnostic, ok := any(e).(interface{ ProgramFailureSummary() string }); ok {
		event.programDiagnostic = diagnostic.ProgramFailureSummary()
	}
	status := "failed"
	if nested, ok := any(e).(interface{ NestedCallSkipped() bool }); ok && nested.NestedCallSkipped() {
		event.skipReason, event.failure = event.failure, ""
		status = "skipped"
	}
	s.projectRuntime(platformruntime.Event{
		Kind: platformruntime.EventToolFinished, TaskID: string(e.TaskID), InvocationID: string(e.ExecutionID),
		CapabilityID: e.ToolName, Status: status, Duration: event.duration,
	})
	s.finish(event, e.Effects)
}
func (s *feed) finish(event finish, effects []tools.Effect) {
	for _, effect := range effects {
		if effect.IsFile() && effect.File.Op == tools.FileCreate {
			event.created = effect.File.Path
		}
		if p := effect.Process; p != nil {
			if p.Background {
				event.process = p.ProcessID
			} else if p.TimedOut {
				event.exit = "timed out"
			} else {
				event.exit = fmt.Sprintf("exit %d", p.ExitCode)
			}
		}
	}
	s.emit(update{activity: event})
}
func (s *feed) DiffEvent(e diffrecorder.DiffEvent) {
	s.TurnRecorder.DiffEvent(e)
	change := Change{Path: e.Path, Diff: displayText(e.Diff), File: filePreview(e.After, e.AfterMissing)}
	s.emit(update{activity: recordedDiff{task: e.TaskID, change: change}})
}
func (s *feed) OnSteerInjected(_ context.Context, e runner.SteerInjected) {
	if e.Depth != 0 {
		return
	}
	for _, m := range e.Messages {
		if m.Role == "user" && strings.TrimSpace(m.Content) != "" {
			s.emit(update{block: message{"you", m.Content}})
		}
	}
}
func (s *feed) PlanUpdated(task string, p code.Plan) {
	s.TurnRecorder.PlanUpdated(task, p)
	s.emit(update{activity: formatPlan(p)})
}
func (s *feed) ModeChanged(e engine.ModeChanged) {
	s.emit(update{mode: &e})
}
