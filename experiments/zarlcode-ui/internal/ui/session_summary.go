package ui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

const (
	summaryFailuresLink = "summary-failures"
	summaryChecksLink   = "summary-checks"
	summaryPlanLink     = "summary-plan"
	summaryJobsLink     = "summary-jobs"
)

func (row line) isSummaryLink() bool {
	switch row.section {
	case summaryFailuresLink, summaryChecksLink, summaryPlanLink, summaryJobsLink:
		return true
	}
	return false
}

func (c *chats) openSummaryEvidence(section string) {
	switch section {
	case summaryFailuresLink:
		c.openReview(reviewFilter{name: "Failures", failures: true})
		c.focusDirectoryDetail()
	case summaryChecksLink:
		c.openChecks()
		c.focusDirectoryDetail()
	case summaryPlanLink:
		c.inspectTab(InspectorTabs.PLAN)
	case summaryJobsLink:
		c.inspectTab(InspectorTabs.PROCESSES)
	}
}

func (c *chats) sessionSummary(rows *detailRows) {
	s := &c.items[c.current]
	t := &s.thread
	agents := t.RuntimeSnapshot().Agents
	status := t.Status()
	switch {
	case s.missingRecord != "":
		status = "saved transcript unavailable"
	case s.binding.removed:
		status = "worktree removed · transcript only"
	case !t.Busy() && s.sourceID != "":
		status += " · restored history"
	}
	rows.plain("Session: " + summaryText(status))
	rows.plain(fmt.Sprintf("%d call%s · %d run%s · %d changed path%s",
		t.CallCount(), plural(t.CallCount()), len(agents), plural(len(agents)), t.FileCount(), plural(t.FileCount())))

	var checks checkTally
	var failures int
	owners := make(map[int]int) // recorded change message -> associated call, if any
	for id := 1; id <= t.CallCount(); id++ {
		call := t.Tool(id)
		if call.ChangeMessage != 0 {
			owners[call.ChangeMessage] = id
		}
		if callFailed(call) {
			failures++
		}
		if check, ok := call.Check(); ok {
			checks.record(check)
		}
	}

	if failures == 0 {
		rows.add("No recorded failed calls.", muted, false)
	} else {
		rows.summaryLink(summaryFailuresLink, fmt.Sprintf("↗ Failed calls · %d", failures))
	}
	if checks.total() == 0 {
		rows.add("No recognized checks recorded.", muted, false)
	} else {
		rows.summaryLink(summaryChecksLink, fmt.Sprintf("↗ Recognized checks · %d", checks.total()))
		rows.plain(fmt.Sprintf("Exit 0: %d · Nonzero exit: %d\nRunning: %d · Timed out: %d\nMissing exit evidence: %d",
			checks.zero, checks.nonzero, checks.running, checks.timedOut, checks.unknown))
		if checks.skipped > 0 {
			rows.plain(fmt.Sprintf("Skipped: %d", checks.skipped))
		}
		rows.add("Exit status only; no per-file coverage inferred.", muted, false)
	}

	rows.summaryOutstanding(s)

	rows.title("Recorded changes")
	if t.FileCount() == 0 {
		rows.add("No file changes recorded.", muted, false)
		return
	}
	if checks.zero == 0 {
		rows.add("Unverified · no check with exit 0 recorded.", amber, false)
	}
	rows.summaryChanges(t, owners, agents)
}

func (rows *detailRows) summaryOutstanding(s *conversation) {
	t := &s.thread
	completed, total := t.PlanProgress()
	planCalls, _, planFailed := t.PlanActivity()
	planRunning := len(planCalls) > 0 && !t.Tool(planCalls[len(planCalls)-1]).Done
	planOpen := completed < total || planFailed || planRunning
	queued := len(t.Queued())
	retry := !t.Busy() && t.FailedPrompt() != ""
	var runningJobs, failedJobs int
	for _, job := range t.Processes() {
		if job.Running {
			runningJobs++
		} else if job.ExitCode != 0 {
			failedJobs++
		}
	}
	if !planOpen && queued == 0 && !retry && runningJobs+failedJobs == 0 {
		return
	}
	rows.title("Outstanding work")
	if planOpen {
		label := fmt.Sprintf("↗ Plan · %d/%d complete", completed, total)
		rows.summaryLink(summaryPlanLink, label)
		if planRunning {
			rows.plain("Plan operation running.")
		} else if planFailed {
			rows.plain("Last plan operation failed.")
		}
		if remaining := total - completed; remaining > 0 {
			rows.plain(fmt.Sprintf("%d remaining · %d in progress", remaining, t.ActivePlanSteps()))
		}
	}
	if runningJobs+failedJobs > 0 {
		rows.summaryLink(summaryJobsLink, fmt.Sprintf("↗ Jobs · %d running · %d failed", runningJobs, failedJobs))
	}
	if retry {
		if s.binding.removed {
			rows.plain("Last turn did not finish; retry unavailable.")
		} else {
			rows.plain("Last turn did not finish; Retry is available in chat.")
		}
	}
	if queued > 0 {
		rows.plain(fmt.Sprintf("%d queued follow-up%s · manage in chat", queued, plural(queued)))
	}
}

func (rows *detailRows) summaryLink(section, text string) {
	rows.rows = append(rows.rows, line{section: section, text: ansi.Truncate(text, rows.columns, "…"), tint: steel})
}

func (rows *detailRows) summaryChanges(t *session.Thread, owners map[int]int, agents map[string]platformruntime.Agent) {
	// Match the agent by its task ID, never by the current launch target or by
	// proximity to another tool. Ambiguous task associations stay unknown.
	byTask := make(map[string]platformruntime.Agent, len(agents))
	for _, agent := range agents {
		if agent.TaskID == "" {
			continue
		}
		if _, duplicate := byTask[agent.TaskID]; duplicate {
			byTask[agent.TaskID] = platformruntime.Agent{}
		} else {
			byTask[agent.TaskID] = agent
		}
	}
	// Revisions can outnumber linked calls, notably in restored transcripts.
	// Keep one virtual action per revision, without a detail-preview row limit.
	for file := 0; file < t.FileCount(); file++ {
		messages := t.FileRevisions(file)
		path := summaryText(t.ChangeAt(messages[0]).Path)
		rows.rows = append(rows.rows, line{heading: true, tint: steel,
			text: ansi.Truncate(fmt.Sprintf("%s · %d revision%s", cmp.Or(path, "Path not recorded"), len(messages), plural(len(messages))), rows.columns, "…")})
		for revision, message := range messages {
			id := owners[message]
			label := fmt.Sprintf("↗ Diff %d/%d", revision+1, len(messages))
			var agent platformruntime.Agent
			if id != 0 {
				label += fmt.Sprintf(" · #%d", id)
				agent = byTask[t.Tool(id).TaskID]
			}
			rows.rows = append(rows.rows, line{call: id, diffMessage: message + 1, text: label, tint: steel})
			attribution := "Agent not recorded"
			if agent.ID != "" {
				attribution = cmp.Or(summaryText(agent.Name), "Agent") + " · " +
					cmp.Or(summaryText(agent.Provider), "Provider not recorded") + " / " +
					cmp.Or(summaryText(agent.Model), "Model not recorded")
			}
			for i, part := range strings.Split(ansi.Hardwrap(attribution, rows.columns, true), "\n") {
				rows.rows = append(rows.rows, line{text: part, tint: muted, soft: i > 0})
			}
		}
	}
}

func summaryText(text string) string {
	text = transcript.RedactToolInputText(ansi.Strip(text))
	text = strings.Join(strings.Fields(transcript.EscapeToolInputControls(text)), " ")
	const maxBytes = 180
	if len(text) > maxBytes {
		return strings.ToValidUTF8(text[:maxBytes], "") + "…"
	}
	return text
}
