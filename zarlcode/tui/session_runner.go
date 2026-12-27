package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

type setupFailedEffect struct {
	PromptToRender string
	Attachments    []attachmentMetadata
	ToastChanged   bool
}

type conversationStartedEffect struct {
	PromptToRender string
	Attachments    []attachmentMetadata
}

type toolCompletedEffect struct {
	LoadedSkillName string
}

type sessionEffect struct {
	ToastChanged bool
	Accepted     bool
}

func (s *Session) applyTurnSetupFailed(e turnSetupFailedMsg) setupFailedEffect {
	s.logEvent("run setup failed", e.Error)
	s.SetErrorToast("setup: " + e.Error)
	s.reconcileTopLevelRun()
	return setupFailedEffect{
		PromptToRender: trimPromptForNotice(e.Prompt),
		Attachments:    s.TakeSubmittedAttachments(),
		ToastChanged:   true,
	}
}

func (s *Session) applyConversationStarted(e teasink.ConversationStartedMsg, now time.Time) conversationStartedEffect {
	if _, active := s.Run.tasks[e.TaskID]; active {
		return conversationStartedEffect{}
	}
	s.LastParentToolCallID = e.ParentToolCallID
	s.LastAgentName = e.AgentName
	s.logEvent("run started", e.TaskID)
	effect := conversationStartedEffect{PromptToRender: s.consumeStartedPrompt(e.Prompt)}

	switch {
	case e.Depth == 0:
		ordinal := s.workingSet().StartTurn(e.TaskID)
		s.checkpoints().StartTurn(e.TaskID, ordinal, now)
		s.Run.reset()
		s.Run.providerObservationRootID = e.TaskID
		s.Run.Running = true
		effect.Attachments = s.TakeSubmittedAttachments()
		s.Run.activeTopLevel = e.TaskID
		s.Run.performance = PerformanceDiagnostics{TaskID: e.TaskID, Provider: e.Provider, Model: e.Model}
	case e.Depth > 0:
		if e.Depth > s.Run.maxDepth {
			s.Run.maxDepth = e.Depth
		}
	}
	if s.Run.tasks == nil {
		s.Run.tasks = make(map[string]taskAccounting)
	}
	s.Run.tasks[e.TaskID] = taskAccounting{
		depth: e.Depth, provider: e.Provider, model: e.Model, price: s.taskPrice(e),
		providerObservationRetired: s.Run.activeTopLevel == "",
	}

	return effect
}

func (s *Session) applyContent(e teasink.ContentMsg) {
	s.Run.observeStream(e.TaskID, e.Depth, e.Delta, ActivityPhases.ACTIVITYRESPONDING)
	if e.Depth == 0 {
		s.Run.turnOutBytes += len(e.Delta)
	}
}

func (s *Session) applyThinking(e teasink.ThinkingMsg) {
	s.Run.observeStream(e.TaskID, e.Depth, e.Delta, ActivityPhases.ACTIVITYTHINKING)
	// Reasoning tokens are billed/generated like output, so they count toward
	// the top-level turn's throughput. The text itself is a view concern,
	// rendered by the timeline's thinking item.
	if e.Depth == 0 {
		s.Run.turnOutBytes += len(e.Delta)
	}
}

func (s *Session) applyToolStarted(e teasink.ToolStartedMsg) {
	s.Run.observeEfficiencyStart(e)
	s.Run.startActivityTool(e.TaskID, e.Depth, toolEventKey(e.ExecutionID, e.ToolID), toolEventKey(e.ParentExecutionID, e.ParentToolID), e.ToolName)
	if e.ParentToolID != "" || e.ParentExecutionID != "" {
		s.Run.startNestedTool(toolEventKey(e.ExecutionID, e.ToolID))
		s.logEvent("nested tool started", e.ToolName)
		return
	}
	s.logEvent("tool started", e.ToolName)
	s.Run.toolsRunning++
	if e.Depth > s.Run.maxDepth {
		s.Run.maxDepth = e.Depth
	}
	if e.ToolName == "skill_load" {
		if name, ok := e.Parameters["name"].(string); ok {
			if s.PendingSkillNames == nil {
				s.PendingSkillNames = make(map[string]string)
			}
			s.PendingSkillNames[toolEventKey(e.ExecutionID, e.ToolID)] = name
		}
	}
}

func (s *Session) applyWorkspaceWaitStarted(e teasink.WorkspaceWaitStartedMsg) {
	s.Run.waitActivityTool(e.TaskID, e.Depth, toolEventKey(e.ExecutionID, e.ToolID), true)
	s.logEvent("workspace wait started", e.ToolName)
}

func (s *Session) applyWorkspaceWaitEnded(e teasink.WorkspaceWaitEndedMsg) {
	if e.Outcome == tools.WorkspaceWaitOutcomes.WORKSPACEWAITCANCELLED {
		s.Run.finishActivityTool(e.TaskID, e.Depth, toolEventKey(e.ExecutionID, e.ToolID))
	} else {
		s.Run.waitActivityTool(e.TaskID, e.Depth, toolEventKey(e.ExecutionID, e.ToolID), false)
	}
	s.logEvent("workspace wait ended", e.ToolName)
}

func (s *Session) applyToolCompleted(e teasink.ToolCompletedMsg) toolCompletedEffect {
	s.Run.observeEfficiencyFinish(e.TaskID, e.Depth, e.ExecutionID, e.ToolID, e.ToolName, e.Result, false)
	s.Run.finishActivityTool(e.TaskID, e.Depth, toolEventKey(e.ExecutionID, e.ToolID))
	if e.ParentToolID != "" || e.ParentExecutionID != "" {
		s.Run.finishNestedTool(toolEventKey(e.ExecutionID, e.ToolID), e.ToolName, e.Duration, false)
		s.logEvent("nested tool completed", e.ToolName)
		return toolCompletedEffect{}
	}
	s.LastToolResult = e.Result
	s.LastToolEffects = e.Effects
	s.logEvent("tool completed", e.ToolName)
	s.Run.foldTool(e.ToolName, e.Duration, false)

	if e.ToolName != "skill_load" {
		return toolCompletedEffect{}
	}
	name, ok := s.PendingSkillNames[toolEventKey(e.ExecutionID, e.ToolID)]
	if ok {
		delete(s.PendingSkillNames, toolEventKey(e.ExecutionID, e.ToolID))
	}
	return toolCompletedEffect{LoadedSkillName: name}
}

func (s *Session) applyToolFailed(e teasink.ToolFailedMsg) {
	s.Run.observeEfficiencyFinish(e.TaskID, e.Depth, e.ExecutionID, e.ToolID, e.ToolName, nil, true)
	s.Run.finishActivityTool(e.TaskID, e.Depth, toolEventKey(e.ExecutionID, e.ToolID))
	if e.ParentToolID != "" || e.ParentExecutionID != "" {
		s.Run.finishNestedTool(toolEventKey(e.ExecutionID, e.ToolID), e.ToolName, e.Duration, true)
		s.logEvent("nested tool failed", e.ToolName+" ✗")
		return
	}
	s.LastToolEffects = e.Effects
	s.logEvent("tool failed", e.ToolName+" ✗")
	s.Run.foldTool(e.ToolName, e.Duration, true)
	if e.ToolName == "skill_load" {
		delete(s.PendingSkillNames, toolEventKey(e.ExecutionID, e.ToolID))
	}
}

func (s *Session) applyDiff(e teasink.DiffMsg) {
	mutation := s.workingSet().RecordDiff(e.Path, e.Diff)
	s.logEvent("diff", e.Path)
	if e.Before != nil || e.After != nil || e.BeforeMissing || e.AfterMissing {
		s.checkpoints().RecordMutation(mutation, e.Before, e.BeforeMissing, e.After, e.AfterMissing)
	}
}

func (s *Session) applyPlanUpdated(e teasink.PlanUpdatedMsg) {
	done := 0
	for _, st := range e.Plan.Steps {
		if st.Status.String() == "completed" {
			done++
		}
	}
	s.logEvent("plan", fmt.Sprintf("%d/%d steps", done, len(e.Plan.Steps)))
	s.Plan = e.Plan
}

func (s *Session) applyIterationCompleted(e teasink.IterationCompletedMsg) {
	s.observeIterationTiming(e)
	if s.Run.acceptsActivity(e.TaskID, e.Depth) {
		s.Run.activity.phase = ActivityPhases.ACTIVITYWORKING
	}
	if e.Usage != nil {
		s.logEvent("iteration", fmt.Sprintf("#%d in=%d out=%d", e.Iter, e.Usage.PromptTokens, e.Usage.CompletionTokens))
	}
	if e.Depth == 0 {
		delta := e.Delta
		if s.Run.tasks[e.TaskID].attempt > 0 {
			delta = nil
		}
		s.Run.foldIteration(e.Usage, delta)
		s.Run.setContextBreakdown(e.Context)
		s.Run.toolSurface = e.ToolSurface
		s.maybeWarnCompaction()
	}
}

func (s *Session) applyCompactionApplied(e teasink.CompactionAppliedMsg) {
	s.logEvent("compaction", fmt.Sprintf("%d→%d msgs engine=%s", e.MessagesBefore, e.MessagesAfter, e.Engine))
	if e.Depth == 0 {
		s.Run.foldCompaction(e.MessagesBefore, e.MessagesAfter, e.BytesTrimmed, e.Engine)
		if task, ok := s.Run.tasks[e.TaskID]; ok && task.depth == 0 && s.Run.performance.TaskID == e.TaskID {
			s.Run.performance.Compactions++
		}
	}
}

func (s *Session) applySteerInjected(e teasink.SteerInjectedMsg) {
	s.logEvent("steer", fmt.Sprintf("%d msgs", len(e.Messages)))
}

// applyConversationEnded settles every accepted task once before presenting its
// outcome. Terminal errors consume usage just like successful invocations.
func (s *Session) applyConversationEnded(e teasink.ConversationEndedMsg, now time.Time) sessionEffect {
	s.LastParentToolCallID = e.ParentToolCallID
	s.logEvent("run ended", fmt.Sprintf("reason=%s iter=%d dur=%v", e.Reason, e.Iterations, e.Duration.Round(time.Millisecond)))
	task, accepted := s.Run.tasks[e.TaskID]
	if !accepted || task.depth != e.Depth {
		return sessionEffect{}
	}
	delete(s.Run.tasks, e.TaskID)
	if e.Depth == 0 {
		s.workingSet().CompleteTurn(e.TaskID)
		s.checkpoints().CompleteTurn(e.TaskID, now)
	}
	if e.Depth == 0 {
		s.Run.foldTurnComplete(e.TotalUsage, e.Duration, e.Iterations, task.price)
		p := &s.Run.performance
		p.Settled, p.Duration = true, e.Duration
		p.UsageReported = e.TotalUsage != nil
		p.ReportedCompletionTokens = 0
		if e.TotalUsage != nil {
			p.ReportedCompletionTokens = e.TotalUsage.CompletionTokens
		}
		s.Run.activeTopLevel = ""
	} else {
		s.Run.foldSubAgentUsage(e.TotalUsage, task.price)
	}

	if e.Reason == runner.TerminalError {
		if e.Depth > 0 {
			// Child failure must still reach canonical terminal projection; it
			// does not end the parent run or replace its error toast.
			return sessionEffect{Accepted: true}
		}
		msg := userFacingProviderError(e.Error)
		if e.RateLimit != nil {
			msg = formatRateLimit(e.RateLimit)
		}
		s.SetErrorToast("provider error: " + msg)
		s.reconcileTopLevelRun()
		return sessionEffect{ToastChanged: true, Accepted: true}
	}

	return sessionEffect{Accepted: true}
}

// reconcileTopLevelRun idempotently clears UI-visible live state. The command
// completion path calls this as a safety net when a terminal sink event is
// missing; normal terminal events have already cleared it through folding.
func (s *Session) reconcileTopLevelRun() {
	if !s.Run.Running && s.Run.activeTopLevel == "" {
		return
	}
	s.Run.Running = false
	s.Run.activity = runActivity{}
	s.Run.activeTopLevel = ""
	s.Run.bumpRevision()
}

// reconcileMissingTerminal retires observed tasks only after the runtime's
// completion marker proves the turn and its children have drained. No usage or
// successful terminal outcome is inferred from that marker.
func (s *Session) reconcileMissingTerminal(now time.Time) {
	for taskID, task := range s.Run.tasks {
		if task.depth == 0 {
			s.workingSet().CompleteTurn(taskID)
			s.checkpoints().CompleteTurn(taskID, now)
		}
	}
	clear(s.Run.tasks)
	s.Run.toolsRunning = 0
	s.Run.nestedRunning = 0
	clear(s.Run.nestedActive)
	s.reconcileTopLevelRun()
}

type providerErrorEnvelope struct {
	Error   providerErrorBody `json:"error"`
	Detail  string            `json:"detail"`
	Message string            `json:"message"`
}

type providerErrorBody struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
	Param   string `json:"param"`
}

func userFacingProviderError(raw string) string {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return "provider request failed"
	}
	if parsed, ok := parseProviderJSONError(msg); ok {
		return sanitizeUIError(parsed)
	}
	return sanitizeUIError(msg)
}

// formatRateLimit renders a rate-limit error for the user directly from its
// structured fields — no re-parsing of Error() text. Permanent quota
// exhaustion reads as a usage-limit notice; otherwise it appends a concrete
// "try again" hint and the provider's human message (never raw JSON).
func formatRateLimit(e *llm.RateLimitError) string {
	out := "rate limit"
	if e.Permanent {
		out = "usage limit reached"
	}
	if when := rateLimitWhen(e); when != "" {
		out += " — " + when
	}
	if detail := strings.TrimSpace(e.Message); detail != "" {
		out += ": " + detail
	}
	return out
}

// rateLimitWhen renders the "try again" hint. A clock time is only clear for
// a reset within the day; for longer windows a humanized duration ("resets
// in 2 days") reads better than a bare time-of-day.
func rateLimitWhen(e *llm.RateLimitError) string {
	switch {
	case !e.ResetAt.IsZero():
		if d := time.Until(e.ResetAt); d > 12*time.Hour {
			return "resets in " + humanizeDuration(d)
		}
		return "resets at " + e.ResetAt.Format(time.Kitchen)
	case e.RetryAfter > 0:
		return "retry in " + humanizeDuration(e.RetryAfter)
	default:
		return ""
	}
}

// humanizeDuration renders d in the largest sensible unit for a wait hint.
func humanizeDuration(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours())/24)
	case d >= time.Hour:
		d = d.Round(time.Minute)
		if m := int(d.Minutes()) % 60; m > 0 {
			return fmt.Sprintf("%dh%dm", int(d.Hours()), m)
		}
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Round(time.Minute).Minutes()))
	default:
		return fmt.Sprintf("%ds", int(d.Round(time.Second).Seconds()))
	}
}

func parseProviderJSONError(msg string) (string, bool) {
	raw := strings.TrimSpace(msg)
	// Some transports quote the complete error string. Unquote that layer
	// before looking for the JSON envelope so escaped braces and quotes become
	// valid JSON again.
	if unquoted, err := strconv.Unquote(raw); err == nil {
		raw = unquoted
	}
	if i := strings.Index(raw, "{"); i >= 0 {
		raw = raw[i:]
	}
	var env providerErrorEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return "", false
	}
	message := env.Error.Message
	if message == "" {
		message = env.Detail
	}
	if message == "" {
		message = env.Message
	}
	if message == "" {
		return "", false
	}
	parts := []string{message}
	var meta []string
	if env.Error.Type != "" {
		meta = append(meta, env.Error.Type)
	}
	if env.Error.Code != "" {
		meta = append(meta, "code "+env.Error.Code)
	}
	if env.Error.Param != "" {
		meta = append(meta, "param "+env.Error.Param)
	}
	if len(meta) > 0 {
		parts = append(parts, "("+strings.Join(meta, "; ")+")")
	}
	return strings.Join(parts, " "), true
}
func (s *Session) consumeStartedPrompt(prompt string) string {
	if prompt == "" {
		return ""
	}
	if s.SkipStartedPrompt == "" {
		return prompt
	}
	skip := s.SkipStartedPrompt
	s.SkipStartedPrompt = ""
	if prompt == skip {
		return ""
	}
	return prompt
}

func trimPromptForNotice(prompt string) string {
	if strings.TrimSpace(prompt) == "" {
		return ""
	}
	return prompt
}
