package ui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

// A single keyboard-navigable selector shares the existing copyable detail
// surface. The selected identity belongs to the conversation, not the widget.
type directory struct {
	visible, gitVisible, logs *f.Property[bool]
	showList                  *f.Property[bool]
	list                      *f.VirtualList
	labels                    []string
	lanes                     []platformruntime.Lane
	clock                     time.Time
	timeline                  timelineMotion
	capabilities              []capability.Descriptor
	gitReview
	inventory
	canCopy                               *f.Property[bool]
	showTaskControls, showRun, showReview *f.Property[bool]
	compareLabel                          *f.Property[string]
	activeRun                             platformruntime.Agent
	reviewIDs                             []int
}

func (c *chats) directoryControls() f.Element {
	d := &c.inspector.directory
	d.visible = f.NewProperty(false)
	d.gitVisible = f.NewProperty(false)
	d.logs = f.NewProperty(false)
	d.canCopy = f.NewProperty(false)
	d.canSwitch = f.NewProperty(false)
	d.canCompare = f.NewProperty(false)
	d.canReturn = f.NewProperty(false)
	d.showList = f.NewProperty(true)
	d.showTaskControls = f.NewProperty(false)
	return f.FlexColumn(
		c.inventoryControls(), c.taskControls(),
		f.FlexRow(
			f.Button("Worktrees").ID("git-worktrees").Small().Variant(f.Outline).BindVisible(d.canSwitch).OnClick(func() {
				c.items[c.current].gitChild = ""
				c.inspectTab(InspectorTabs.GIT)
			}),
			label("Read only", muted).MinWidth(f.Px(0)), space(),
			c.gitRecordedButton(),
			f.Button("Compare base").ID("git-compare").Small().Variant(f.Outline).BindVisible(d.canCompare).
				Description("Compare this isolated worktree against its original base commit").OnClick(c.compareGit),
			f.Button("Return to Git").ID("git-return").Small().Variant(f.Outline).BindVisible(d.canReturn).
				OnClick(func() { c.inspectTab(InspectorTabs.GIT) }),
			f.Button("Copy diff").ID("git-copy").Small().Variant(f.Ghost).BindVisible(d.canCopy).
				Description("Copy the displayed, redacted diff preview").OnClick(func() { c.copyText(c.inspector.ui, d.body) }),
			f.Button("refresh").ID("git-refresh").Small().Variant(f.Outline).OnClick(func() {
				if d.comparing {
					c.compareGit()
					return
				}
				c.inspectTab(InspectorTabs.GIT)
			})).BindVisible(d.gitVisible).Align(f.AlignCenter),
	).Gap(spaceXS).BindVisible(d.visible).NoShrink()
}

func (c *chats) directoryItems() f.Element {
	d := &c.inspector.directory
	return f.NewVirtualList(f.VirtualListOptions{
		RowHeight: rowHeightCompact, FontFamily: f.MonospaceFont,
		AccessibleLabel: func(index int) string { return d.labels[index] },
		OnSelect:        c.chooseDirectory,
		OnKey:           c.agentKey,
		OnActivate: func(index int) {
			c.chooseDirectory(index)
			c.focusDirectoryDetail()
		},
		Paint: func(r *f.Renderer, index int, b f.Rect, state f.VirtualRowState) {
			if state.Selected {
				r.Fill(b, 2, selection)
			} else if state.Hovered {
				r.Fill(b, 2, graphite)
			}
			if state.Focused {
				r.Fill(f.Rect{X: b.X, Y: b.Y, W: 2, H: b.H}, 0, focus)
			}
			b.X += spaceSM
			b.W -= spaceLG
			if c.items[c.current].tab == InspectorTabs.AGENTS {
				d.paintLane(r, index, b, c.inspector.ui.ReducedMotion)
				return
			}
			if d.gitVisible.Get() && index < len(d.entries) {
				// Keep staged and unstaged copies of the same path distinct.
				entry := d.entries[index]
				side, shade := "M", amber
				if entry.file.Untracked {
					side, shade = "?", muted
				} else if entry.staged {
					side, shade = "S", sage
				}
				r.Text(b, side, metaSize, headingWeight, shade, false)
				inset := spaceLG * r.TextScale()
				b.X += inset
				b.W -= inset
				path := transcript.EscapeToolInputControls(entry.file.Path)
				measure := rendererTextWidth(r, toolTextSize, toolTextWeight)
				if measure(path) > b.W {
					dir, name := filepath.Split(path)
					if dir != "" {
						prefix, _ := fitToolText(dir, max(b.W-measure(name), b.W/4), measure)
						path = prefix + name
					}
				}
				paintToolLabel(r, b, path)
				return
			}
			paintToolLabel(r, b, d.labels[index])
		},
	}).ID("inspector-items").Into(&d.list).NoShrink().BindVisible(d.showList)
}

func (c *chats) chooseDirectory(index int) {
	d := &c.inspector.directory
	if index < 0 || index >= len(d.labels) {
		return
	}
	s := &c.items[c.current]
	switch s.tab {
	case InspectorTabs.AGENTS:
		id := d.lanes[index].Agent.ID
		if s.agentID == id {
			return
		}
		if d.activeRun.ID != id {
			c.rememberInspector()
		}
		s.agentID = id
	case InspectorTabs.CATALOG:
		s.requestedProfile = ""
		s.capabilityID = d.capabilities[index].ID
	case InspectorTabs.REVIEW:
		s.filter.call = d.reviewIDs[index]
	case InspectorTabs.GIT:
		if len(d.candidates) > 0 {
			s.gitChild = d.candidates[index]
			c.inspectTab(InspectorTabs.GIT)
			return
		}
		if index == d.gitReview.selected {
			return
		}
		d.selectFile(c.gitRoot(), index)
	default:
		return
	}
	c.syncInspector()
}

func (c *chats) directoryDetail(rows *detailRows) string {
	d := &c.inspector.directory
	s := &c.items[c.current]
	d.labels = d.labels[:0]
	selected := -1
	var heading string
	d.canCopy.Set(s.tab == InspectorTabs.GIT && d.copyable)
	comparing := s.tab == InspectorTabs.GIT && d.comparing
	d.showList.Set(!(s.tab == InspectorTabs.REVIEW && s.filter.summary))
	d.canReturn.Set(comparing)
	d.canCompare.Set(s.tab == InspectorTabs.GIT && !comparing && s.gitChild == "" && s.binding.managed.Root != "" && !s.binding.removed)
	d.inventory.visible.Set(s.tab == InspectorTabs.CATALOG)
	d.showReview.Set(s.tab == InspectorTabs.REVIEW)
	d.showRun.Set(false)
	switch s.tab {
	case InspectorTabs.REVIEW:
		heading, selected = c.reviewDetail(rows)
	case InspectorTabs.GIT:
		d.showList.Set(len(d.candidates) > 0 || c.inspector.showTree.Get())
		heading = "Git"
		d.canSwitch.Set(!comparing && s.gitChild != "")
		if comparing {
			heading = "Git · Compare base"
			rows.title("Net tracked preview against the original base")
			rows.plain("Untracked contents are excluded.")
			rows.patch(d.body)
			break
		}
		if s.gitChild != "" {
			heading += " · " + transcript.EscapeToolInputControls(s.gitChild)
		}
		if len(d.candidates) > 0 {
			heading = fmt.Sprintf("Choose a worktree · %d", len(d.candidates))
			for _, candidate := range d.candidates {
				d.labels = append(d.labels, "worktree  ·  "+transcript.EscapeToolInputControls(candidate))
			}
		}
		if d.branch != "" {
			heading += "  ·  " + d.branch
		}
		for _, entry := range d.entries {
			d.labels = append(d.labels, entry.label())
		}
		selected = d.gitReview.selected
		if selected >= 0 {
			rows.title(d.labels[selected])
		}
		rows.patch(d.body)
	case InspectorTabs.AGENTS:
		c.syncTimeline()
		heading = fmt.Sprintf("Agent runs · %d", len(d.lanes))
		var running, failed int
		for index, lane := range d.lanes {
			a := lane.Agent
			switch runState(a) {
			case ActivityStates.RUNNING:
				running++
			case ActivityStates.FAILED:
				failed++
			}
			if a.ID == s.agentID || index == 0 {
				selected = index
			}
			d.labels = append(d.labels, laneDescription(lane, d.clock))
			if a.RecordOrder == 0 && a.FinishedAt.IsZero() && s.thread.Busy() {
				c.inspector.poll = true
				c.inspector.next = d.clock.Add(time.Second)
			}
		}
		d.showList.Set(len(d.lanes) != 0)
		if running > 0 {
			heading += fmt.Sprintf(" · %d running", running)
		}
		if failed > 0 {
			heading += fmt.Sprintf(" · %d failed", failed)
		}
		if selected < 0 {
			rows.plain("No live agent runs or recorded runs in this session.")
		} else {
			d.showRun.Set(true)
			d.activeRun = d.lanes[selected].Agent
			if s.compareID == "" {
				d.compareLabel.Set("Compare")
			} else {
				d.compareLabel.Set("Clear compare")
			}
			c.runComparison(rows, d.activeRun)
			c.agentDetail(rows, d.activeRun)
			if d.lanes[selected].Timed {
				rows.plain(fmt.Sprintf("Start offset: +%s", d.lanes[selected].Offset.Round(time.Millisecond)))
			}
		}
	case InspectorTabs.CATALOG:
		heading, selected = c.catalogDetail(rows)
	}
	d.showTaskControls.Set(d.showRun.Get() || d.showReview.Get())
	// Fit short directories to their contents and keep the detail pane visible.
	list := d.list.Root().Flex
	list.Width = f.Length{}
	switch {
	case s.tab == InspectorTabs.GIT && c.inspector.showTree.Get():
		list.Width, list.Height = f.Px(c.fileRailWidth()), f.Length{}
	case s.tab == InspectorTabs.AGENTS || s.tab == InspectorTabs.GIT:
		list.Height = f.TextPx(float64(min(4, len(d.labels)) * rowHeightCompact))
	default:
		list.Height = f.Px(4 * rowHeightCompact)
	}
	d.list.SetCount(len(d.labels))
	if d.list.Selected() != selected {
		d.list.Select(selected)
	}
	return heading
}

func agentName(a platformruntime.Agent) string {
	return cmp.Or(a.Name, a.Model, "Agent")
}

func (c *chats) focusDirectoryDetail() {
	i := &c.inspector
	i.ui.FocusWidget("inspect-body")
	for index, row := range i.rows {
		if row.detailAction() {
			i.view.Select(index)
			i.view.Reveal(index)
			return
		}
	}
}

func (c *chats) agentDetail(rows *detailRows, agent platformruntime.Agent) {
	d := &c.inspector.directory
	t := &c.items[c.current].thread
	rows.add(agentName(agent)+" · "+runStatus(agent), visualStatus(runState(agent)).Color, true)
	if agent.Purpose != "" {
		rows.title("Task")
		purpose, rest, _ := strings.Cut(strings.TrimSpace(agent.Purpose), "\n")
		rows.plain(purpose)
		if strings.TrimSpace(rest) != "" {
			rows.add("[task preview]", muted, false)
		}
	} else {
		rows.add("Task not recorded", muted, false)
	}
	if agent.Result != "" {
		rows.title("Result preview")
		rows.plain(agent.Result)
	} else if runState(agent) != ActivityStates.RUNNING {
		rows.add("No result text recorded", muted, false)
	}
	if agent.ParentID != "" {
		for _, lane := range d.lanes {
			if lane.Agent.ID == agent.ParentID {
				rows.runRelation("↖ Parent: ", lane.Agent)
				break
			}
		}
	}
	for _, lane := range d.lanes {
		if lane.Agent.ParentID == agent.ID && lane.Agent.ID != agent.ID {
			rows.runRelation("↳ Child: ", lane.Agent)
		}
	}
	ids := runCalls(t, agent)
	rows.runEvidence(t, ids)
	if agent.ParentID != "" {
		switch runState(agent) {
		case ActivityStates.RUNNING:
			if t.Busy() {
				rows.add("Stop ends the whole turn, not just this child.", muted, false)
			}
		case ActivityStates.FAILED:
			rows.rows = append(rows.rows, line{text: "↗ Draft follow-up", section: "agent-follow-up", tint: steel})
		}
	}
	rows.title("Run details")
	rows.plain("Provider: " + cmp.Or(agent.Provider, "not recorded"))
	rows.plain("Model: " + cmp.Or(agent.Model, "not recorded"))
	rows.plain(runMetrics(agent, d.clock))
	if agent.Skills != "" {
		rows.plain("Skills: " + agent.Skills)
	}
	if len(ids) > 1 {
		rows.title("Earlier calls")
		for _, id := range ids[:len(ids)-1] {
			rows.runCall(id, t.Tool(id))
		}
	}
}

func (rows *detailRows) runRelation(prefix string, agent platformruntime.Agent) {
	rows.rows = append(rows.rows, line{
		text: ansi.Truncate(prefix+agentName(agent)+" · "+runStatus(agent), rows.columns, "…"), agentLink: agent.ID, tint: steel,
	})
}

// An unassigned reservation must not inherit unowned calls from the session.
func runCalls(t *session.Thread, agent platformruntime.Agent) []int {
	if agent.TaskID == "" {
		return nil
	}
	return t.CallsForTask(agent.TaskID)
}

func (rows *detailRows) runEvidence(t *session.Thread, ids []int) {
	if len(ids) == 0 {
		rows.add("No calls attributed to this run", muted, false)
		return
	}
	rows.title(fmt.Sprintf("Latest call · %d in this run", len(ids)))
	id := ids[len(ids)-1] // Handles are assigned in call-start order, not finish order.
	rows.runCall(id, t.Tool(id))

	var checkCount, changeCount, failureCount, lastCheck, lastChange, lastFailure int
	for _, id := range ids {
		call := t.Tool(id)
		if call.ChangeMessage != 0 {
			changeCount++
			lastChange = id
		}
		if _, ok := call.Check(); ok {
			checkCount++
			lastCheck = id
		}
		if callFailed(call) {
			failureCount++
			lastFailure = id
		}
	}
	for _, link := range []struct {
		section, label string
		call           int
	}{
		{runChangesLink, fmt.Sprintf("Changed files · %d recorded edit%s", changeCount, plural(changeCount)), lastChange},
		{runChecksLink, fmt.Sprintf("Checks · %d", checkCount), lastCheck},
		{runFailuresLink, fmt.Sprintf("Failures · %d", failureCount), lastFailure},
	} {
		if link.call != 0 {
			shade := steel
			if link.section == runFailuresLink {
				shade = salmon
			}
			rows.rows = append(rows.rows, line{text: "↗ " + link.label, call: link.call, section: link.section, tint: shade})
		}
	}
}

func (rows *detailRows) runCall(id int, call session.Call) {
	if len(rows.rows) >= 3500 {
		return
	}
	text := fmt.Sprintf("↗ #%d · %s · %s", id, callStatus(call), summary(call))
	if call.Duration > 0 {
		text += " · " + platformruntime.FormatDuration(call.Duration)
	}
	rows.rows = append(rows.rows, line{text: ansi.Truncate(strings.Join(strings.Fields(text), " "), rows.columns, "…"), call: id, tint: visualStatus(callState(call)).Color})
}

func (row line) detailAction() bool {
	return row.call != 0 || row.diffMessage != 0 || row.agentLink != "" || row.section == "agent-follow-up" || row.isSummaryLink()
}

func (c *chats) activateDetail(index int) {
	i := &c.inspector
	if index < 0 || index >= len(i.rows) {
		return
	}
	row := i.rows[index]
	if row.agentLink != "" {
		c.focusRun(row.agentLink)
		return
	}
	if row.section == "agent-follow-up" && c.items[c.current].tab == InspectorTabs.AGENTS {
		c.draftAgentFollowUp()
		return
	}
	switch c.items[c.current].tab {
	case InspectorTabs.AGENTS:
		if row.call != 0 && c.openRunEvidence(row.section, row.call) {
			return
		}
	case InspectorTabs.REVIEW:
		if row.diffMessage != 0 {
			c.openRecorded(row.diffMessage-1, InspectorTabs.DIFF)
			return
		}
		if row.isSummaryLink() {
			c.openSummaryEvidence(row.section)
			return
		}
	}
	if row.call != 0 {
		c.pinCall(row.call)
	}
}

// A follow-up is a draft for the parent, not a replay of an agent prompt.
// Reference the observed run without importing its task or output.
func (c *chats) draftAgentFollowUp() {
	if c.draft.Get() != "" {
		c.status.Set("Keep or clear your draft before preparing a follow-up")
		return
	}
	agent := c.inspector.activeRun
	if agent.ParentID != "" && runState(agent) == ActivityStates.FAILED {
		c.appendDraft(fmt.Sprintf("Review the failure of child run %q in this session. Check what changed before the failure and propose a safe retry plan. Do not retry yet.", agent.ID))
		c.inspector.ui.Announce("Follow-up drafted. Review it before sending.")
	}
}

func (c *chats) processLogs() {
	s := &c.items[c.current]
	s.processID = s.thread.Tool(c.inspector.cache.id).Process
	c.inspectTab(InspectorTabs.PROCESSES)
}
