package tui

import (
	"fmt"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

// PerformanceDiagnostics describes the current or last root task, excluding descendants.
// Client-observed durations are not server decode speed; completed iteration phases
// omit failed preparation, backoff and other unobserved work.
type PerformanceDiagnostics struct {
	// ToolEfficiency counts correlated root-turn events, excluding descendants.
	ToolEfficiency                                   ToolEfficiencyDiagnostics
	TaskID, Provider, Model, CurrentMode             string
	Attempts, AttemptsWithUsage                      int
	ProviderDuration, CallbackDuration               time.Duration
	LastAttempt                                      int
	LastAttemptDuration                              time.Duration
	TimeToFirstOutput                                *time.Duration
	LastAttemptUsageReported                         bool
	LastAttemptUsage                                 llm.Usage
	CompletedIterations, LastIteration               int
	RequestPreparationDuration, ToolDispatchDuration time.Duration
	ToolSurface                                      runner.ToolSurface
	Compactions                                      int
	Settled                                          bool
	Duration                                         time.Duration
	ReportedCompletionTokens                         int
	ReportedTokensPerSecond                          float64
	UsageReported                                    bool
	// BeforeCaptureDuration covers synchronous reservation and snapshot work.
	BeforeCaptureDuration time.Duration
	// BeforeQueueDuration measures enqueue to FIFO head, excluding command scheduling.
	BeforeQueueDuration time.Duration
	// BeforeSaveDuration covers the recovery save, excluding FIFO wait and model execution.
	BeforeSaveDuration time.Duration
	// BeforeSaveBudget is the workload allowance, excluding capture and queue time.
	BeforeSaveBudget time.Duration
	// BeforeCheckpoint separates contention from actual replay verification.
	BeforeCheckpoint db.CheckpointStats
	// BeforeSaveFailed distinguishes failed recovery writes from previous model activity.
	BeforeSaveFailed bool
	// LastInputFrame is the latest UI key/paste to frame construction time, not terminal paint.
	LastInputFrame time.Duration
}

// The BEFORE operation stays at the head of the FIFO through runner delivery.
// A standalone root or a different generation has no matching save to report.
func (m *UI) observeBeforeSaveTiming() {
	current, op := m.sessionPersistCurrent, m.liveOperation
	if op == nil || op.sessionID != m.session.ID || current == nil ||
		current.before == nil || current.beforeGeneration != op.generation {
		return
	}
	m.session.Run.performance.BeforeCaptureDuration = current.before.enqueued.Sub(current.before.captureStarted)
	m.session.Run.performance.BeforeQueueDuration = current.before.queueWait
	m.session.Run.performance.BeforeSaveDuration = time.Duration(current.before.saveNanos.Load())
	m.session.Run.performance.BeforeSaveBudget = time.Duration(current.before.budgetNanos.Load())
	m.session.Run.performance.BeforeCheckpoint = current.before.progress.Snapshot()
}

// PerformanceDiagnostics returns an owned transient snapshot for the current or last root task.
func (m *UI) PerformanceDiagnostics() PerformanceDiagnostics {
	p := m.session.Run.performance
	p.LastInputFrame = m.lastInputFrame
	if p.TimeToFirstOutput != nil {
		p.TimeToFirstOutput = new(*p.TimeToFirstOutput)
	}
	p.CurrentMode = "BUILD"
	if m.session.PlanMode {
		p.CurrentMode = "PLAN"
	}
	if !p.Settled && p.TaskID != "" {
		p.Duration = time.Since(m.session.Run.turnStartedAt)
		p.UsageReported = p.AttemptsWithUsage > 0
	}
	if p.UsageReported && p.Duration > 0 {
		p.ReportedTokensPerSecond = float64(p.ReportedCompletionTokens) / p.Duration.Seconds()
	}
	return p
}

func (s *RunState) observeAttemptTiming(e teasink.ProviderAttemptSettledMsg) {
	p := &s.performance
	p.Attempts++
	p.ProviderDuration += e.Duration
	p.CallbackDuration += e.CallbackDuration
	p.LastAttempt, p.LastAttemptDuration = e.Attempt, e.Duration
	p.TimeToFirstOutput = nil
	if e.TimeToFirstOutput != nil {
		p.TimeToFirstOutput = new(*e.TimeToFirstOutput)
	}
	p.LastAttemptUsageReported = e.Usage != nil
	p.LastAttemptUsage = llm.Usage{}
	if e.Usage != nil {
		p.AttemptsWithUsage++
		p.ReportedCompletionTokens += e.Usage.CompletionTokens
		p.LastAttemptUsage = *e.Usage
	}
}

func (s *Session) observeIterationTiming(e teasink.IterationCompletedMsg) {
	task, ok := s.Run.tasks[e.TaskID]
	if !ok || task.depth != e.Depth || e.Depth != 0 || (task.iterationSeen && e.Iter <= task.iteration) {
		return
	}
	task.iterationSeen, task.iteration = true, e.Iter
	s.Run.tasks[e.TaskID] = task
	p := &s.Run.performance
	p.CompletedIterations++
	p.LastIteration = e.Iter
	p.RequestPreparationDuration += e.RequestPreparationDuration
	p.ToolDispatchDuration += e.ToolDispatchDuration
	p.ToolSurface = e.ToolSurface
}

func checkpointWork(stats db.CheckpointStats) string {
	work := fmt.Sprintf("writer wait %s · replay %d links · %d KiB", stats.WriterWait.Round(time.Millisecond), stats.ReplayLinks, stats.ReplayBytes/1024)
	if stats.ReusedPrefix {
		work += " · verified prefix reused"
	}
	return work
}

func (m *UI) performanceLines(width int) []string {
	p := m.PerformanceDiagnostics()
	if p.BeforeSaveFailed {
		return []string{fmt.Sprintf("before-turn save failed · %s · budget %s", p.BeforeSaveDuration.Round(time.Millisecond), p.BeforeSaveBudget.Round(time.Millisecond)), checkpointWork(p.BeforeCheckpoint)}
	}
	if p.TaskID == "" {
		return nil
	}
	first := "none"
	if p.TimeToFirstOutput != nil {
		first = p.TimeToFirstOutput.Round(time.Millisecond).String()
	}
	lines := []string{
		fmt.Sprintf("root only · current mode %s", p.CurrentMode),
		fmt.Sprintf("%d attempts · provider %s", p.Attempts, p.ProviderDuration.Round(time.Millisecond)),
		fmt.Sprintf("callbacks %s (inside provider)", p.CallbackDuration.Round(time.Millisecond)),
		fmt.Sprintf("attempt %d · first output %s", p.LastAttempt, first),
		fmt.Sprintf("completed iterations %d (partial phases)", p.CompletedIterations),
		fmt.Sprintf("prep %s · tools %s", p.RequestPreparationDuration.Round(time.Millisecond), p.ToolDispatchDuration.Round(time.Millisecond)),
	}
	lines = append(lines, toolEfficiencyLines(p.ToolEfficiency)...)
	if p.BeforeSaveDuration > 0 {
		lines = append(lines, fmt.Sprintf("capture %s · queue %s", p.BeforeCaptureDuration.Round(time.Microsecond), p.BeforeQueueDuration.Round(time.Microsecond)))
		lines = append(lines, "before-turn save "+p.BeforeSaveDuration.Round(time.Microsecond).String(), checkpointWork(p.BeforeCheckpoint))
	}
	if p.LastInputFrame > 0 {
		lines = append(lines, "last input → frame "+p.LastInputFrame.Round(time.Microsecond).String())
	}
	if p.LastAttemptUsageReported {
		lines = append(lines, fmt.Sprintf("attempt cache read %d · create %d", p.LastAttemptUsage.CachedTokens, p.LastAttemptUsage.CacheCreationTokens))
	} else {
		lines = append(lines, "attempt usage/cache unreported")
	}
	if p.CompletedIterations > 0 {
		lines = append(lines, fmt.Sprintf("iter %d tools %d · %d B · changed %t", p.LastIteration, p.ToolSurface.Count, p.ToolSurface.JSONBytes, p.ToolSurface.Changed))
	}
	if p.UsageReported {
		lines = append(lines, fmt.Sprintf("%.1f reported tok/s end-to-end", p.ReportedTokensPerSecond))
	}
	lines = append(lines, fmt.Sprintf("compactions %d · observations, not causes", p.Compactions), "not server decode speed; usage may be partial")
	for i, line := range lines {
		lines[i] = ansi.Truncate(palette.Muted.On(line), width, "…")
	}
	return lines
}
