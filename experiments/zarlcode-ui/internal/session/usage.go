package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Usage is a window-owned projection of observed token flow and root context.
// Cached is included in Input. Total uses reported totals, falling back to
// input plus output only when reading a legacy session without that field.
type Usage struct {
	Total, Input, Output, Cached int
	// ContextUsed is the last root iteration's working-history bytes divided
	// by four (rounded up), not a tokenizer count or the full provider request.
	// Window is the active runner's context budget, including any reserve.
	ContextUsed, Window int
	// Reported includes explicit zero. Partial means some observed attempts
	// omitted usage, or saved history is missing data or coverage information.
	Reported, Partial bool
	// HistoryMissing distinguishes an absent or unusable saved rollup from
	// a present rollup with only partial or unreported usage.
	HistoryMissing          bool
	ContextKnown, Estimated bool
	// Notice contains classified root operational feedback, never error bodies.
	Notice string
}

// Usage returns the latest cached projection. Call on the UI thread, like
// PollFrame. It does not consult the runner, storage, or the provider.
func (t *Thread) Usage() Usage { return t.usage.Usage }

type usageProjection struct {
	Usage
	cost                        reportedCharges
	sequence                    uint64
	retry, terminal, compaction string
}

func (u *usageProjection) clearContext() {
	u.ContextUsed, u.ContextKnown, u.Estimated = 0, false, false
}

func (u *usageProjection) resetNotices() {
	u.retry, u.terminal, u.compaction, u.Notice = "", "", "", ""
}

// Seed the recorder and presentation together before the first resumed turn.
func (m *usageMeter) restore(u *usageProjection, raw []byte, hasHistory bool) {
	var saved *savedUsage
	if json.Unmarshal(raw, &saved) != nil || saved == nil || saved.In < 0 || saved.Out < 0 || saved.Cached < 0 || saved.In > math.MaxInt-saved.Out || saved.Cached > saved.In {
		u.HistoryMissing, u.Partial = hasHistory, hasHistory
		u.cost.Partial = hasHistory
		m.evidence = desktopEvidence{HistoryMissing: hasHistory, Partial: hasHistory, Cost: u.cost}
		return
	}
	m.snapshot = saved.SessionUsageSnapshot
	u.Input, u.Output, u.Cached, u.Total = saved.In, saved.Out, saved.Cached, saved.In+saved.Out
	u.Reported = saved.In != 0 || saved.Out != 0 || saved.Cached != 0
	var coverage bool
	for _, target := range saved.CacheTargets {
		coverage = coverage || target.SettledTasks > 0 || target.CompactorCalls > 0
		u.Reported = u.Reported || target.ReportedZeroUsageTasks > 0
		u.Partial = u.Partial || target.MissingUsageTasks > 0
	}
	u.HistoryMissing = hasHistory && !u.Reported && !coverage && saved.Turns == 0
	u.Partial = u.Partial || u.HistoryMissing || saved.CacheDiagnosticsLegacy || (!coverage && (hasHistory || u.Reported || saved.Turns > 0))
	u.cost.Partial = hasHistory
	if d := saved.Desktop; d != nil && d.Total >= 0 && (d.Reported || d.Total == 0 && !u.Reported) {
		u.Total, u.Reported = d.Total, d.Reported
		u.HistoryMissing, u.Partial = d.HistoryMissing, d.Partial || d.HistoryMissing
		u.cost.Partial = d.Cost.Partial || d.HistoryMissing
		if len(d.Cost.Amounts) > 32 {
			u.cost.Partial = true
		} else {
			for currency, amount := range d.Cost.Amounts {
				if !validCurrency(currency) || amount < 0 {
					delete(d.Cost.Amounts, currency)
					u.cost.Partial = true
				}
			}
			u.cost.Amounts = d.Cost.Amounts
		}
	}
	m.evidence = desktopEvidence{Total: u.Total, Reported: u.Reported, Partial: u.Partial, HistoryMissing: u.HistoryMissing, Cost: u.cost}
}

type usageKind uint8

const (
	usageAttempt usageKind = iota
	usageCompactor
	usageStart
	usageContext
	usageRetry
	usageCompacted
)

type usageUpdate struct {
	kind    usageKind
	totals  settledTotals
	root    bool
	context int
	notice  string
}

func (u *usageProjection) apply(e usageUpdate) {
	switch e.kind {
	case usageAttempt, usageCompactor:
		// Root and child callbacks can publish out of order. Each update is
		// cumulative; do not replace newer totals with an older snapshot.
		if v := e.totals; v.sequence > u.sequence {
			u.sequence = v.sequence
			u.Input, u.Output, u.Cached, u.Total = v.input, v.output, v.cached, v.Total
			u.Reported, u.Partial, u.cost = v.Reported, v.Partial, v.Cost
		}
		if e.root && e.kind == usageAttempt {
			u.retry = e.notice
		} else if e.root && e.notice != "" {
			u.compaction = e.notice
		}
	case usageStart:
		u.clearContext()
	case usageContext:
		u.ContextUsed, u.ContextKnown, u.Estimated = e.context, true, true
	case usageRetry:
		u.retry = e.notice
	case usageCompacted:
		u.clearContext()
		u.compaction = e.notice
	}
	u.updateNotice()
}

func (u *usageProjection) updateNotice() {
	u.Notice = u.terminal
	if u.Notice == "" {
		u.Notice = u.retry
	}
	if u.compaction != "" {
		if u.Notice != "" {
			u.Notice += " · "
		}
		u.Notice += u.compaction
	}
}

func (s *feed) emitUsage(e usageUpdate) { s.emit(update{activity: e}) }

// Attempts include failed and retried streams. Child attempts are independent;
// iteration and conversation aggregates must not be added to these snapshots.
func (s *feed) OnProviderAttemptSettled(ctx context.Context, e runner.ProviderAttemptSettled) {
	s.TurnRecorder.OnProviderAttemptSettled(ctx, e)
	u := usageUpdate{kind: usageAttempt, root: e.Depth == 0}
	u.totals = s.meter.observe(e.Usage, e.Execution, u.root)
	if u.root {
		if rate, ok := errors.AsType[*llm.RateLimitError](e.Err); ok {
			u.notice = rateLimitNotice(rate)
		}
	}
	s.emitUsage(u)
}

func (s *feed) OnIterationCompleted(ctx context.Context, e runner.IterationCompleted) {
	s.TurnRecorder.OnIterationCompleted(ctx, e)
	if e.Depth == 0 && e.Context != nil {
		b := e.Context
		bytes := b.SystemBytes + b.UserBytes + b.AssistantBytes + b.ToolBytes
		s.emitUsage(usageUpdate{kind: usageContext, context: (bytes + 3) / 4})
	}
}

func (s *feed) OnCompactionApplied(ctx context.Context, e runner.CompactionApplied) {
	s.TurnRecorder.OnCompactionApplied(ctx, e)
	if e.Depth != 0 {
		return
	}
	notice := "Context compacted"
	switch {
	case e.MessagesAfter < e.MessagesBefore:
		notice = fmt.Sprintf("Context compacted (%d → %d messages)", e.MessagesBefore, e.MessagesAfter)
	case e.BytesTrimmed > 0:
		notice = fmt.Sprintf("Context compacted (%d bytes trimmed)", e.BytesTrimmed)
	}
	s.emitUsage(usageUpdate{kind: usageCompacted, notice: notice})
}

func (s *feed) OnCompactionSettled(ctx context.Context, e runner.CompactionSettled) {
	s.TurnRecorder.OnCompactionSettled(ctx, e)
	s.meter.compactor(e)
	u := usageUpdate{kind: usageCompactor, root: e.Depth == 0}
	u.totals = s.meter.observe(e.Inference.Usage, e.Inference.Execution, false)
	if u.root && e.Err != nil {
		u.notice = "Context compaction attempt failed"
		if rate, ok := errors.AsType[*llm.RateLimitError](e.Err); ok {
			u.notice = "Context compaction: " + rateLimitNotice(rate)
		}
	}
	s.emitUsage(u)
}

func (s *feed) OnDiagnostic(ctx context.Context, e runner.Diagnostic) {
	s.TurnRecorder.OnDiagnostic(ctx, e)
	if e.Depth != 0 {
		return
	}
	var notice string
	switch e.Kind {
	case "rate_limit_retry":
		notice = "Provider rate limited; retry scheduled"
	case "empty_stream_retry":
		notice = "Provider returned an empty stream; retry scheduled"
	default:
		return
	}
	if e.Attempt > 0 && e.Limit > 0 {
		notice += fmt.Sprintf(" (%d/%d)", e.Attempt, e.Limit)
	}
	if e.Backoff > 0 {
		notice += " after " + platformruntime.FormatDuration(e.Backoff)
	}
	s.emitUsage(usageUpdate{kind: usageRetry, notice: notice})
}

func rateLimitNotice(rate *llm.RateLimitError) string {
	switch {
	case rate == nil:
		return ""
	case rate.Permanent:
		return "Provider quota exhausted"
	case rate.RetryAfter > 0:
		return "Provider rate limited · retry after " + platformruntime.FormatDuration(rate.RetryAfter)
	case !rate.ResetAt.IsZero():
		return "Provider rate limited · resets " + rate.ResetAt.UTC().Format(time.RFC3339)
	default:
		return "Provider rate limited"
	}
}
