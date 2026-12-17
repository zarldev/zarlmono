package engine

import (
	"context"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/diffrecorder"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// TurnRecorder is a synchronous LiveSink for a single submission. Root and
// child callbacks can overlap. There is no delivery queue: on return from a
// callback the event has been applied, not necessarily persisted.
type TurnRecorder struct {
	runner.NopSink
	mu          sync.Mutex
	reducer     *transcript.Reducer
	prompt      transcript.UserSubmitted
	tasks       map[string]recordingTask
	skills      map[string]string
	nested      map[string]string // active execution key to tool name
	boundary    TurnBoundary
	persistence transcript.Persistence
	outcome     *TurnError
	err         error
	diffs       map[string]string
	usage       usageDelta
}

type recordingTask struct {
	depth        int
	provider     string
	model        string
	outputIndex  int
	hasIndex     bool
	attemptUsage *llm.Usage
}

// NewTurnRecorder starts from a detached settled history. It records the
// submitted prompt only when the root actually starts.
func NewTurnRecorder(thread transcript.Thread, prompt transcript.UserSubmitted) *TurnRecorder {
	prompt.Attachments = append([]transcript.Attachment(nil), prompt.Attachments...)
	return &TurnRecorder{
		reducer: transcript.NewReducerFrom(thread), prompt: prompt,
		tasks: make(map[string]recordingTask), skills: make(map[string]string), diffs: make(map[string]string),
	}
}

// Snapshot returns the applied prefix, strongest persistence intent and first
// reduction failure. A successful snapshot alone is not a settlement barrier.
func (s *TurnRecorder) Snapshot() (transcript.Thread, transcript.Persistence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reducer.Thread(), s.persistence, s.err
}

func (s *TurnRecorder) observe(change transcript.Change, err error) {
	if s.err == nil {
		s.err = err
	}
	if change.Changed() {
		s.persistence = transcript.StrongerPersistence(s.persistence, change.Persistence)
	}
}

func (s *TurnRecorder) apply(event any) {
	if s.err == nil {
		s.observe(s.reducer.Apply(event))
	}
}

func (s *TurnRecorder) active(id string, depth int) bool {
	task, ok := s.tasks[id]
	return ok && task.depth == depth && s.err == nil
}

// OnConversationStarted binds the root or a child to its canonical occurrence.
func (s *TurnRecorder) OnConversationStarted(_ context.Context, e runner.ConversationStarted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := string(e.TaskID)
	if _, exists := s.tasks[id]; exists || s.boundary.Applied {
		return
	}
	if e.Depth == 0 {
		if s.boundary.TurnID != "" {
			return
		}
		s.boundary.TurnID = id
		if s.prompt.Text != "" || len(s.prompt.Attachments) != 0 {
			s.apply(s.prompt)
		}
	}
	s.tasks[id] = recordingTask{depth: e.Depth, provider: e.Provider, model: e.Model}
	s.apply(transcript.ConversationStart(id, e.Depth, e.AgentName, e.Provider, e.Model, e.Prompt, e.ParentExecutionID, e.ParentToolCallID))
}

// OnContent keeps provider output boundaries independent of delivery chunks.
func (s *TurnRecorder) OnContent(_ context.Context, e runner.Content) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := string(e.TaskID)
	if e.Delta == "" || !s.active(id, e.Depth) {
		return
	}
	if e.ContentOutputIndex != nil {
		task := s.tasks[id]
		if task.hasIndex && task.outputIndex != *e.ContentOutputIndex {
			s.apply(transcript.AssistantSegmentFinished{TurnID: id})
		}
		task.outputIndex, task.hasIndex = *e.ContentOutputIndex, true
		s.tasks[id] = task
	}
	s.apply(transcript.AssistantDelta{TurnID: id, Delta: e.Delta})
}

// OnThinking records reasoning on its owning task.
func (s *TurnRecorder) OnThinking(_ context.Context, e runner.Thinking) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active(string(e.TaskID), e.Depth) {
		s.apply(transcript.ReasoningDelta{TurnID: string(e.TaskID), Delta: e.Delta})
	}
}

// OnIterationCompleted ends one output segment, not the conversation.
func (s *TurnRecorder) OnIterationCompleted(_ context.Context, e runner.IterationCompleted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := string(e.TaskID)
	if s.active(id, e.Depth) {
		task := s.tasks[id]
		task.hasIndex = false
		s.tasks[id] = task
		s.apply(transcript.AssistantSegmentFinished{TurnID: id})
	}
}

// OnToolStarted retains execution identity and a sanitized copy of arguments.
func (s *TurnRecorder) OnToolStarted(_ context.Context, e runner.ToolStarted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active(string(e.TaskID), e.Depth) {
		return
	}
	hint, input := transcript.ToolCallInput(e.ToolName, e.Parameters, e.RawArguments)
	s.apply(transcript.ToolStarted{TurnID: string(e.TaskID), ExecutionID: e.ExecutionID, ToolID: e.ToolID,
		ParentExecutionID: e.ParentExecutionID, ParentToolID: e.ParentToolID, Name: e.ToolName, Argument: hint, Input: input, Sequence: e.Sequence})
	if e.ToolName == "agent_spawn" {
		s.apply(transcript.SpawnReservation(e.ExecutionID, e.ToolID, e.Parameters))
	}
	if e.ParentExecutionID != "" || e.ParentToolID != "" {
		if s.nested == nil {
			s.nested = make(map[string]string)
		}
		s.nested[executionKey(e.ExecutionID, e.ToolID)] = e.ToolName
	} else {
		s.usage.tools++
		if e.ToolName == "skill_load" {
			s.skills[executionKey(e.ExecutionID, e.ToolID)], _ = e.Parameters["name"].(string)
		}
	}
}

func executionKey(execution, tool string) string {
	if execution != "" {
		return execution
	}
	return tool
}

// OnToolOutput updates only an identified execution's bounded preview.
func (s *TurnRecorder) OnToolOutput(_ context.Context, e runner.ToolOutputProgress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ExecutionID != "" && s.active(string(e.TaskID), e.Depth) {
		s.apply(transcript.ToolOutputUpdated{ExecutionID: e.ExecutionID, ToolID: e.ToolID, Output: transcript.ToolOutputPreview(e.Text)})
	}
}

// Consume the start once, even if a terminal callback is repeated.
func (s *TurnRecorder) finishNested(key string, duration time.Duration, failed bool) {
	name, ok := s.nested[key]
	if !ok {
		return
	}
	delete(s.nested, key)
	if failed {
		s.usage.nestedFailed++
	} else {
		s.usage.nestedCompleted++
	}
	s.usage.nestedDuration += duration
	if s.usage.nestedTools == nil {
		s.usage.nestedTools = make(map[string]int)
	}
	s.usage.nestedTools[name]++
}

// OnToolCompleted closes the active execution and records successful skill loads.
func (s *TurnRecorder) OnToolCompleted(_ context.Context, e runner.ToolCompleted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active(string(e.TaskID), e.Depth) {
		return
	}
	s.apply(transcript.ToolResult(e.ExecutionID, e.ToolID, e.Duration, false, tools.Kinds.UNKNOWN, transcript.EffectSummaries(e.Effects)))
	key := executionKey(e.ExecutionID, e.ToolID)
	s.finishNested(key, e.Duration, false)
	if name := s.skills[key]; name != "" && e.ToolName == "skill_load" {
		s.apply(transcript.SkillLoaded{TurnID: string(e.TaskID), Name: name})
		delete(s.skills, key)
	}
}

// OnToolFailed closes both the execution and any pending spawn reservation.
func (s *TurnRecorder) OnToolFailed(_ context.Context, e runner.ToolFailed) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active(string(e.TaskID), e.Depth) {
		return
	}
	s.apply(transcript.ToolResult(e.ExecutionID, e.ToolID, e.Duration, true, e.Kind, transcript.EffectSummaries(e.Effects)))
	key := executionKey(e.ExecutionID, e.ToolID)
	s.finishNested(key, e.Duration, true)
	delete(s.skills, key)
	if e.ToolName == "agent_spawn" {
		s.apply(transcript.SubagentSpawnFailed{SpawnExecutionID: e.ExecutionID, SpawnToolID: e.ToolID, Detail: e.Error})
	}
}

// OnProviderAttemptSettled retains child usage only as a fallback for a
// recovered panic. A normal terminal event replaces, never adds to, this sum.
func (s *TurnRecorder) OnProviderAttemptSettled(_ context.Context, e runner.ProviderAttemptSettled) {
	if e.Depth == 0 || e.Usage == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := string(e.TaskID)
	if !s.active(id, e.Depth) {
		return
	}
	task := s.tasks[id]
	if task.attemptUsage == nil {
		task.attemptUsage = new(llm.Usage)
		s.tasks[id] = task
	}
	u := task.attemptUsage
	u.PromptTokens += e.Usage.PromptTokens
	u.CompletionTokens += e.Usage.CompletionTokens
	u.TotalTokens += e.Usage.TotalTokens
	u.CachedTokens += e.Usage.CachedTokens
	u.CacheCreationTokens += e.Usage.CacheCreationTokens
	u.CacheCreation5mTokens += e.Usage.CacheCreation5mTokens
	u.CacheCreation1hTokens += e.Usage.CacheCreation1hTokens
}

// finishJoinedChildren runs under mu only after the entire group has joined.
// Spawn can recover a panic without a runner terminal callback. Never invent
// a root terminal event or settle a still-running child on root completion.
func (s *TurnRecorder) finishJoinedChildren() {
	for id, task := range s.tasks {
		if task.depth > 0 {
			s.endTask(runner.ConversationEnded{TaskID: taskscope.ID(id), Depth: task.depth, Reason: runner.TerminalError, TotalUsage: task.attemptUsage})
		}
	}
}

// OnConversationEnded settles each task once. A late child remains eligible.
func (s *TurnRecorder) OnConversationEnded(_ context.Context, e runner.ConversationEnded) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endTask(e)
}

func (s *TurnRecorder) endTask(e runner.ConversationEnded) {
	id := string(e.TaskID)
	if !s.active(id, e.Depth) {
		return
	}
	task := s.tasks[id]
	s.usage.settle(usageSettlement{
		provider: task.provider, model: task.model, root: task.depth == 0, usage: e.TotalUsage,
	})
	delete(s.tasks, id)
	end := transcript.ConversationEnd(id, e.Depth, e.Reason)
	notice := transcript.TerminalNotice(e.Reason, e.Iterations)
	if e.Depth == 0 {
		s.boundary.Ended = true
		if e.Reason != runner.TerminalCompleted {
			s.outcome = &TurnError{Reason: e.Reason, Cause: e.Cause}
		}
		s.apply(end)
		if notice != "" {
			s.apply(transcript.NoticeAdded{Text: notice})
		}
		return
	}
	if notice != "" {
		s.apply(transcript.NoticeAdded{TurnID: id, Text: notice})
	}
	s.apply(end)
}

// OnInputsAdmitted preserves each accepted occurrence, including duplicates.
func (s *TurnRecorder) OnInputsAdmitted(_ context.Context, e runner.InputsAdmitted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.boundary.Ended && s.active(string(e.TaskID), e.Depth) {
		applied, err := s.reducer.ApplyInputsAdmitted(e)
		for _, admission := range applied {
			s.observe(admission.Change, nil)
		}
		s.observe(transcript.Change{}, err)
	}
}

// OnWaitingForInputs applies an accepted wait transition.
func (s *TurnRecorder) OnWaitingForInputs(_ context.Context, e runner.WaitingForInputs) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.boundary.Ended && s.active(string(e.TaskID), e.Depth) {
		_, change, err := s.reducer.ApplyWaitingForInputs(e)
		s.observe(change, err)
	}
}

// RequestControlRecorded preserves the exact replay identity, never live authority.
func (s *TurnRecorder) RequestControlRecorded(ctx context.Context, control runner.ReplayControl) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := control.TurnID
	if id == "" {
		id = string(taskscope.IDFrom(ctx))
	}
	s.apply(transcript.ControlRecorded{TurnID: id, Control: control.Clone()})
}

// DiffEvent appends every diff and retains the latest body by path.
func (s *TurnRecorder) DiffEvent(e diffrecorder.DiffEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apply(transcript.DiffAdded{TurnID: e.TaskID, Path: e.Path, Diff: e.Diff})
	s.diffs[e.Path] = e.Diff
}

// PlanUpdated projects the runner-owned plan into canonical history.
func (s *TurnRecorder) PlanUpdated(taskID string, plan code.Plan) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.apply(transcript.PlanUpdated{TurnID: taskID, Plan: clonePlan(plan)})
}

// OnCompactionSettled counts the actual helper invocation even on failure;
// CompactionApplied is a context change and must not add usage a second time.
func (s *TurnRecorder) OnCompactionSettled(_ context.Context, e runner.CompactionSettled) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inference := e.Inference
	s.usage.settle(usageSettlement{
		provider: inference.Provider, model: inference.Model, usage: inference.Usage,
		compactor: true, duration: inference.Duration,
	})
}
