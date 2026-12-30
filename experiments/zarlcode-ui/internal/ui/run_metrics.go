package ui

import (
	"fmt"
	"strings"
	"time"

	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
)

func runLink(a platformruntime.Agent) string {
	label := "↗ Run details · " + a.Status
	if !a.FinishedAt.IsZero() {
		if duration := runDuration(a, a.FinishedAt); duration != "" {
			label += " · " + duration
		}
	}
	if a.UsageReported && a.Tokens > 0 {
		label += fmt.Sprintf(" · %d tokens", a.Tokens)
	}
	return label
}

// Recorded status strings already carry their source. Completed runs observed
// in this window still retain their timing and usage, unlike restored runs.
func runStatus(a platformruntime.Agent) string {
	if a.RecordOrder != 0 {
		if a.Status == "" {
			return "recorded"
		}
		return a.Status
	}
	status := a.Status
	if status == "" {
		status = "state unknown"
	}
	if runState(a) == ActivityStates.RUNNING {
		return status + " · live"
	}
	return status + " · observed"
}

func runDuration(a platformruntime.Agent, now time.Time) string {
	if a.RecordOrder != 0 {
		return ""
	}
	if a.Duration > 0 || (!a.StartedAt.IsZero() && !a.FinishedAt.IsZero() && !a.FinishedAt.Before(a.StartedAt)) {
		return platformruntime.FormatDuration(a.Elapsed(a.FinishedAt))
	}
	if runState(a) == ActivityStates.RUNNING && !a.StartedAt.IsZero() && !now.Before(a.StartedAt) {
		return platformruntime.FormatDuration(a.Elapsed(now))
	}
	return ""
}

func runMetrics(a platformruntime.Agent, now time.Time) string {
	var fields []string
	if duration := runDuration(a, now); duration != "" {
		if runState(a) == ActivityStates.RUNNING {
			fields = append(fields, "Elapsed: "+duration)
		} else {
			fields = append(fields, "Duration: "+duration)
		}
	} else {
		fields = append(fields, "Timing not recorded")
	}
	if a.Iterations > 0 {
		fields = append(fields, fmt.Sprintf("%d iteration%s", a.Iterations, plural(a.Iterations)))
	}
	if !a.UsageReported {
		usage := "Usage not recorded"
		if runState(a) == ActivityStates.RUNNING {
			usage = "Usage not yet reported"
		}
		return strings.Join(append(fields, usage), " · ")
	}
	var usage []string
	if a.Tokens > 0 {
		fields = append(fields, fmt.Sprintf("%d tokens", a.Tokens))
	} else if a.InputTokens == 0 && a.OutputTokens == 0 && a.CachedTokens == 0 {
		fields = append(fields, "Usage reported without token counts")
	}
	if a.InputTokens > 0 || a.OutputTokens > 0 {
		usage = append(usage, fmt.Sprintf("%d in / %d out", a.InputTokens, a.OutputTokens))
	}
	if a.CachedTokens > 0 {
		usage = append(usage, fmt.Sprintf("%d cached", a.CachedTokens))
	}
	return strings.TrimSpace(strings.Join(fields, " · ") + "\n" + strings.Join(usage, " · "))
}
