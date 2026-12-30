package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

// Review filters select occurrences in one conversation, not executable tools.
type reviewFilter struct {
	name     string
	tools    []string
	failures bool
	checks   bool
	changes  bool
	summary  bool
	run      bool
	taskID   string
	call     int
}

func sessionRecap() reviewFilter {
	return reviewFilter{name: "Session summary", summary: true}
}

func (c *chats) openSessionSummary(u *f.UI) {
	c.openReview(sessionRecap())
	u.Post(func() { u.FocusWidget("inspect-body") })
}

func runReview(agent platformruntime.Agent) reviewFilter {
	return reviewFilter{name: "Run activity", run: true, taskID: agent.TaskID}
}

const (
	runChangesLink  = "run-changes"
	runChecksLink   = "run-checks"
	runFailuresLink = "run-failures"
)

func (c *chats) openRunEvidence(section string, call int) bool {
	filter := runReview(c.inspector.directory.activeRun)
	filter.call = call
	switch section {
	case runChangesLink:
		filter.name, filter.changes = "Run changed files", true
	case runChecksLink:
		filter.name, filter.checks = "Run checks", true
	case runFailuresLink:
		filter.name, filter.failures = "Run failures", true
	default:
		return false
	}
	c.openReview(filter)
	c.focusDirectoryDetail()
	return true
}

func (c *chats) openReview(filter reviewFilter) {
	c.items[c.current].filter = filter
	c.inspectTab(InspectorTabs.REVIEW)
	if filter.summary {
		c.inspector.view.Reveal(0)
	}
}

func (filter reviewFilter) matchesTask(call session.Call) bool {
	return !filter.run || (filter.taskID != "" && call.TaskID == filter.taskID)
}

func (filter reviewFilter) includes(call session.Call) bool {
	if !filter.matchesTask(call) {
		return false
	}
	switch {
	case filter.failures:
		return callFailed(call)
	case filter.changes:
		return call.ChangeMessage != 0
	case len(filter.tools) > 0:
		return slices.Contains(filter.tools, call.Name)
	case filter.run:
		return true
	default:
		return callFailed(call) || call.ChangeMessage != 0 || call.Kind == session.ActivityShell || call.Process != ""
	}
}

func (c *chats) reviewDetail(rows *detailRows) (string, int) {
	d := &c.inspector.directory
	s := &c.items[c.current]
	if s.filter.summary {
		d.reviewIDs = d.reviewIDs[:0]
		c.sessionSummary(rows)
		return s.filter.name, -1
	}
	if s.filter.checks {
		return c.checkDetail(rows)
	}
	d.reviewIDs = d.reviewIDs[:0]
	selected := -1
	for id := s.thread.CallCount(); id > 0; id-- {
		call := s.thread.Tool(id)
		if !s.filter.includes(call) {
			continue
		}
		if selected < 0 || s.filter.call == id {
			selected = len(d.reviewIDs)
		}
		d.reviewIDs = append(d.reviewIDs, id)
		label := summary(call)
		if s.filter.changes {
			label = s.thread.ChangeAt(call.ChangeMessage).Path
		}
		d.labels = append(d.labels, fmt.Sprintf("#%d · %s · %s", id, callStatus(call), label))
	}
	heading := fmt.Sprintf("%s · %d", s.filter.name, len(d.reviewIDs))
	if selected < 0 {
		if s.filter.run {
			rows.plain("No matching calls attributed to this run.")
		} else {
			rows.plain("No matching calls in this session.")
		}
		return heading, selected
	}
	id := d.reviewIDs[selected]
	call := s.thread.Tool(id)
	rows.rows = append(rows.rows, line{call: id, heading: true, tint: steel, text: fmt.Sprintf("↗ Inspect #%d  ·  %s", id, callStatus(call))})
	if call.ChangeMessage != 0 {
		change := s.thread.ChangeAt(call.ChangeMessage)
		rows.title(change.Path)
		rows.rows = append(rows.rows, line{call: id, diffMessage: call.ChangeMessage + 1, tint: steel, text: "↗ View recorded diff"})
		rows.patch(change.Diff)
	} else {
		rows.tool(call, InspectorTabs.OUTPUT, call.Output)
	}
	return heading, selected
}

func (c *chats) taskControls() f.Element {
	d := &c.inspector.directory
	d.showRun = f.NewProperty(false)
	d.showReview = f.NewProperty(false)
	d.compareLabel = f.NewProperty("Compare")
	return f.FlexColumn(
		f.FlexRow(
			f.Button("Review run").ID("agent-review").Small().Variant(f.Outline).WithTooltip("Inspect calls from this run").OnClick(func() { c.openReview(runReview(d.activeRun)) }),
			f.Button("Compare").ID("agent-compare").Small().BindText(d.compareLabel).Variant(f.Ghost).WithTooltip("Keep this run visible while selecting another").OnClick(c.compareRun),
			space(), f.Button("Handoff").ID("agent-handoff").Small().Variant(f.Ghost).WithTooltip("Append a summary to the draft without sending").OnClick(c.handoffRun),
		).BindVisible(d.showRun).Align(f.AlignCenter).Background(f.Solid(raised)),
		f.FlexRow(
			f.Button("All").ID("review-all").Small().Variant(f.Ghost).OnClick(func() { c.openReview(reviewFilter{name: "Review"}) }),
			f.Button("Failures").ID("review-failures").Small().Variant(f.Ghost).OnClick(func() { c.openReview(reviewFilter{name: "Failures", failures: true}) }),
			f.Button("Checks").ID("review-checks").Small().Variant(f.Ghost).OnClick(c.openChecks),
			f.Button("Shell").ID("review-shell").Small().Variant(f.Ghost).OnClick(func() { c.openReview(reviewFilter{name: "Shell", tools: []string{"bash", "shell"}}) }),
		).BindVisible(d.showReview).Align(f.AlignCenter).Background(f.Solid(raised)),
	).BindVisible(d.showTaskControls).NoShrink()
}

func (c *chats) compareRun() {
	s := &c.items[c.current]
	if s.compareID != "" {
		s.compareID = ""
	} else {
		s.compareID = c.inspector.directory.activeRun.ID
	}
	c.syncInspector()
}

func runFacts(t *session.Thread, agent platformruntime.Agent, now time.Time) string {
	ids := runCalls(t, agent)
	var failures, changes int
	for _, id := range ids {
		call := t.Tool(id)
		if callFailed(call) {
			failures++
		}
		if call.ChangeMessage != 0 {
			changes++
		}
	}
	facts := agentName(agent) + " · " + runStatus(agent)
	if metrics := runMetrics(agent, now); metrics != "" {
		facts += " · " + metrics
	}
	return fmt.Sprintf("%s\n%d calls · %d failed · %d changes", facts, len(ids), failures, changes)
}

func (c *chats) runComparison(rows *detailRows, active platformruntime.Agent) {
	s := &c.items[c.current]
	if s.compareID == "" {
		return
	}
	if s.compareID == active.ID {
		rows.plain("Choose another run to compare.")
		return
	}
	for _, lane := range c.inspector.directory.lanes {
		base := lane.Agent
		if base.ID != s.compareID {
			continue
		}
		rows.title("Baseline")
		rows.plain(runFacts(&s.thread, base, c.inspector.directory.clock))
		if base.Result != "" {
			rows.plain(ansi.Truncate(strings.Join(strings.Fields(base.Result), " "), 220, "…"))
		}
		rows.title("Selected")
		rows.plain(runFacts(&s.thread, active, c.inspector.directory.clock))
		if active.Result != "" {
			rows.plain(ansi.Truncate(strings.Join(strings.Fields(active.Result), " "), 220, "…"))
		}
		return
	}
}

func (c *chats) handoffRun() {
	s := &c.items[c.current]
	a := c.inspector.directory.activeRun
	var text strings.Builder
	text.WriteString("Continue from this run. Review its evidence before making changes.\n")
	text.WriteString(runFacts(&s.thread, a, c.inspector.directory.clock))
	if a.Purpose != "" {
		fmt.Fprintf(&text, "\nTask: %s", ansi.Truncate(strings.Join(strings.Fields(a.Purpose), " "), 320, "…"))
	}
	// Include stable occurrence references, never copy tool inputs or outputs.
	count := 0
	for _, id := range runCalls(&s.thread, a) {
		call := s.thread.Tool(id)
		if !callFailed(call) && call.ChangeMessage == 0 {
			continue
		}
		if count == 12 {
			text.WriteString("\nMore evidence in Agents.")
			break
		}
		fmt.Fprintf(&text, "\n#%d %s · %s", id, friendlyName(call.Name), callStatus(call))
		if call.ChangeMessage != 0 {
			fmt.Fprintf(&text, " · %q", s.thread.ChangeAt(call.ChangeMessage).Path)
		}
		count++
	}
	c.appendDraft(text.String())
}
