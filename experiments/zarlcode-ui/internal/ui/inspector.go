package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

const inspectorWidth = 456

// Each session remembers its own selection. Zero follows the newest activity.
type inspection struct {
	gitChild                       string
	tab                            InspectorTab
	toolsPinned, toolsHidden       bool
	agentID, compareID             string
	capabilityID, requestedProfile capability.ID
	catalogKind                    capability.Kind
	filter                         reviewFilter
	planFilter                     planFilter
	fileSelection
	pinned      int
	heldAt      int // latest activity when the user selected a call
	expanded    map[int]bool
	disclosed   map[int]bool
	tail        session.ProcessTail
	processID   string
	processTail session.ProcessTail
}

type inspector struct {
	visible, showChat, expandable, tool, files *f.Property[bool]
	moreTools, canGoBack                       *f.Property[bool]
	showRecap                                  *f.Property[bool]
	heading, body, changes, position           *f.Property[string]
	hidden, narrow, poll                       bool
	next                                       time.Time
	changeTree
	groups                              map[int]ActivityRow
	members                             []int
	batch                               *f.VirtualList
	outputScroll, batchScroll           activityScroll
	showBatch, showParent, held, review *f.Property[bool]
	showPlan, hasPlanSteps              *f.Property[bool]
	planProgress                        *f.Property[string]
	panel
	directory
}

// Activity controls can appear in the same frame as the first output. Reveal
// immediately, then correct once after layout unless the user has scrolled.
type activityScroll struct {
	pending bool
	y       float64
}

func (a *activityScroll) follow(list *f.VirtualList) {
	if list.Root().Bounds.H > 0 {
		list.Reveal(list.Count() - 1)
	}
	a.pending, a.y = true, list.Root().ScrollY
}

func (a *activityScroll) settle(list *f.VirtualList) bool {
	if !a.pending {
		return false
	}
	a.pending = false
	root := list.Root()
	if root.ScrollY != a.y || atProcessEnd(root) {
		return false
	}
	list.Reveal(list.Count() - 1)
	return root.ScrollY != a.y
}

func (c *chats) settleActivity() bool {
	i := &c.inspector
	if !i.outputScroll.pending && !i.batchScroll.pending {
		return false
	}
	s := &c.items[c.current]
	if !i.visible.Get() || i.cache.session != c.current || i.cache.tab != s.tab || !i.tool.Get() || s.pinned != 0 {
		i.outputScroll.pending, i.batchScroll.pending = false, false
		return false
	}
	if c.mark.owner == "inspect-body" && (c.mark.dragging || c.mark.available.Get()) {
		i.outputScroll.pending = false
	}
	batchChanged := i.batchScroll.settle(i.batch)
	return i.outputScroll.settle(i.view) || batchChanged
}

func newInspector() inspector {
	return inspector{panel: newPanel(), expandable: f.NewProperty(true), visible: f.NewProperty(true), showChat: f.NewProperty(true), tool: f.NewProperty(true), files: f.NewProperty(false), heading: f.NewProperty("live activity"), changes: f.NewProperty("Changes"), position: f.NewProperty("")}
}

func (c *chats) showInspector(open bool) {
	i := &c.inspector
	if !i.narrow {
		i.hidden = !open
	}
	if open && (c.width < 1100 || i.wide) && c.sidebar.Get() {
		c.showSidebar(false)
	}
	i.visible.Set(open)

	i.showChat.Set(!i.narrow || !open)
	if !open {
		i.poll = false
	}
	c.layoutDividers()
	c.reflow()
	c.syncInspector()
}

func (tab InspectorTab) widgetID() string {
	if tab == InspectorTabs.TERMINALVIEW {
		return tab.String()
	}
	return "inspect-" + tab.String()
}

func (c *chats) inspectTab(tab InspectorTab) {
	s := &c.items[c.current]
	if s.tab != tab || s.presented.recorded != s.recordedMessage || s.presented.agent != s.agentID || s.presented.filter.name != s.filter.name || s.presented.process != s.processID {
		c.rememberInspector()
	}
	if tab != InspectorTabs.DIFF && tab != InspectorTabs.FILE {
		s.recordedMessage = 0
	}
	if tab == InspectorTabs.CATALOG {
		c.inspector.inventory.refresh(c.launch.Root)
	}
	if tab == InspectorTabs.REVIEW && s.filter.name == "" {
		s.filter = reviewFilter{name: "Review"}
	}
	if tab == InspectorTabs.GIT {
		c.refreshGit("")
	}
	s.tab = tab
	c.showInspector(true)
}

func (c *chats) inspectorPane(u *f.UI) f.Element {
	c.inspector.ui = u
	i := &c.inspector
	i.moreTools = f.NewProperty(false)
	i.canGoBack = f.NewProperty(false)
	i.showRecap = f.NewProperty(false)
	button := func(tab InspectorTab) f.Element {
		name := tab.String()
		if tab == InspectorTabs.LIVE {
			name = "activity"
		}
		name = strings.ToUpper(name[:1]) + name[1:]
		return f.Button(name).ID(tab.widgetID()).Small().Padding(spaceXS, 2).FontSize(metaSize).
			Variant(f.Ghost).OnClick(func() { c.inspectTab(tab) })
	}
	preview := c.previewPane(u)
	i.showBatch = f.NewProperty(false)
	i.showParent = f.NewProperty(false)
	i.held = f.NewProperty(false)
	i.review = f.NewProperty(false)
	i.showPlan = f.NewProperty(false)
	i.hasPlanSteps = f.NewProperty(false)
	i.planProgress = f.NewProperty("")
	review := func(tab InspectorTab) f.Element {
		name := tab.String()
		return f.Button("view " + name).ID("activity-" + name).Small().Variant(f.Outline).
			AccessibleName("View recorded " + name + " for selected edit").BindVisible(i.review).
			OnClick(func() {
				call := c.items[c.current].thread.Tool(i.cache.id)
				c.openRecorded(call.ChangeMessage, tab)
			})
	}
	tree := c.changesView()
	return f.FlexColumn(
		f.FlexRow(
			button(InspectorTabs.LIVE).Description("Follow tool calls").Grow(7).Basis(f.Px(0)).MinWidth(f.Px(0)),
			button(InspectorTabs.AGENTS).Description("Agent runs and delegation").Grow(6).Basis(f.Px(0)).MinWidth(f.Px(0)),
			button(InspectorTabs.PLAN).BindText(i.planLabel).Grow(5).Basis(f.Px(0)).MinWidth(f.Px(0)),
			button(InspectorTabs.CHANGES).BindText(i.changes).Description("Files changed in this session").Grow(9).Basis(f.Px(0)).MinWidth(f.Px(0)),
			button(InspectorTabs.GIT).Description("Git workspace status").Grow(4).Basis(f.Px(0)).MinWidth(f.Px(0)),
			iconAction("inspector-tools", "More inspector tools", lucide.Ellipsis, func() {
				s := &c.items[c.current]
				s.toolsPinned, s.toolsHidden = !i.moreTools.Get(), i.moreTools.Get()
				c.syncInspector()
			}),
			iconAction("expand-inspector", "Expand inspector", lucide.Maximize2, c.expandInspector).BindVisible(i.expandable),
			iconAction("hide-inspector", "Hide inspector", lucide.PanelRightClose, func() { c.showInspector(false) }),
		).ID("run-tools").Gap(1).Align(f.AlignCenter).NoShrink().Background(f.Solid(raised)),
		f.FlexRow(
			button(InspectorTabs.REVIEW).Description("Review recorded activity").Grow(6).Basis(f.Px(0)).MinWidth(f.Px(0)),
			button(InspectorTabs.PROCESSES).BindText(i.jobs).Description("Process logs · count shows running processes").Grow(10).Basis(f.Px(0)).MinWidth(f.Px(0)),
			c.terminalButton(u),
			button(InspectorTabs.PREVIEW).BindText(c.preview.label).Description("Preview a local page").Grow(9).Basis(f.Px(0)).MinWidth(f.Px(0)),
			button(InspectorTabs.CATALOG).Description("Tools, skills and agents").Grow(7).Basis(f.Px(0)).MinWidth(f.Px(0)),
		).ID("workspace-tools").BindVisible(i.moreTools).Gap(1).Align(f.AlignCenter).NoShrink().Background(f.Solid(raised)), rule(),
		preview,
		c.terminalPane(u),
		f.FlexColumn(
			c.directoryControls(),
			c.processRows(),
			c.processLinks(),
			f.FlexRow(label("", muted).ID("activity-position").BindText(i.position).MinWidth(f.Px(0)), space(),
				c.toolDisplayControl(),
				f.Button("Back to batch").ID("activity-parent").Small().Variant(f.Ghost).BindVisible(i.showParent).OnClick(func() {
					if parent := c.batchMember(0); parent != 0 {
						c.pinCall(parent)
					}
				}),
				f.Button("Follow").ID("activity-follow").Small().Variant(f.Outline).BindVisible(i.held).OnClick(func() {
					c.items[c.current].pinned = 0
					c.inspectTab(InspectorTabs.LIVE)
				}),
			).BindVisible(i.tool).Align(f.AlignCenter).NoShrink(),
			c.batchRows(),
			f.FlexRow(button(InspectorTabs.OUTPUT), button(InspectorTabs.INPUT), button(InspectorTabs.RAW), space(),
				review(InspectorTabs.DIFF), review(InspectorTabs.FILE),
				f.Button("Logs").Small().ID("activity-logs").AccessibleName("View process logs").BindVisible(i.logs).OnClick(c.processLogs),
			).Gap(spaceXS).BindVisible(i.tool).Align(f.AlignCenter).NoShrink(),
			f.FlexRow(button(InspectorTabs.DIFF), button(InspectorTabs.FILE), c.gitLinks(), space(), c.revisionControls(),
				iconAction("changes-prev", "Previous file", lucide.ArrowUp, func() { c.browseFile(-1) }),
				iconAction("changes-next", "Next file", lucide.ArrowDown, func() { c.browseFile(1) }),
			).ID("change-controls").BindVisible(i.files).Align(f.AlignCenter).NoShrink().Background(f.Solid(raised)),
			f.FlexRow(
				iconAction("inspector-back", c.commandHint("inspector.back", "Back"), lucide.ArrowLeft, func() { c.inspectorBack(u) }).
					Size(compactActionSize, compactActionSize).BindVisible(i.canGoBack),
				c.changeTreeToggle(),
				chromeHeading("").ID("inspect-heading").BindText(i.heading).Grow(1),
				f.Button("Summary").ID("session-summary").Small().Variant(f.Ghost).FontSize(metaSize).
					BindVisible(i.showRecap).Description("Session changes, checks and outstanding work · /recap").
					OnClick(func() { c.openReview(sessionRecap()) }).NoShrink(),
				f.Button("New output").ID("process-new-output").Small().Variant(f.Ghost).FontSize(metaSize).
					Padding(spaceXS, 0).Height(f.TextPx(22)).NoShrink().Description("Catch up to the latest process output").
					BindVisible(i.newOutput).OnClick(c.catchUpProcess),
				// Keep the log viewport steady when the catch-up button appears.
				f.FlexRow().Height(f.TextPx(22)).BindVisible(i.processes),
			).Align(f.AlignCenter).NoShrink(),
			c.planControls(),
			f.FlexColumn(tree, c.directoryItems(), c.detailView()).ID("inspector-reader").
				Gap(spaceSM).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0)).MinHeight(f.Px(0)),
		).Gap(spaceSM).Grow(1).Basis(f.Px(0)).BindVisible(i.details),
	).ID("inspector").Padding(spaceSM).Gap(spaceSM).Width(f.Px(inspectorWidth)).NoShrink().Background(f.Solid(raised))
}

func callState(call session.Call) ActivityState {
	switch {
	case !call.Done:
		return ActivityStates.RUNNING
	case callFailed(call):
		return ActivityStates.FAILED
	case call.Process != "":
		return ActivityStates.BACKGROUND
	default:
		return ActivityStates.DONE
	}
}

func callStatus(call session.Call) string {
	if call.Done && call.Exit != "" && call.Failure == "" {
		return call.Exit
	}
	return callState(call).String()
}

func agentHeading(t *session.Thread) string {
	if !t.Busy() {
		return "Activity"
	}
	d := t.Delegation()
	if n := d.Active + d.Starting; n > 0 {
		return "Activity · " + subAgentCount(n)
	}
	return "Activity"
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (c *chats) syncInspector() {
	i := &c.inspector
	s := &c.items[c.current]
	t := &s.thread
	i.poll = false
	i.expandable.Set(!i.narrow)
	c.syncGitLinks()
	files := s.tab == InspectorTabs.CHANGES || s.tab == InspectorTabs.DIFF || s.tab == InspectorTabs.FILE
	if !files || !i.visible.Get() || t.FileCount() == 0 {
		if i.paths.Count() != 0 {
			i.paths.SetCount(0)
		}
		i.multiple.Set(false)
	}
	terminal := i.visible.Get() && s.tab == InspectorTabs.TERMINALVIEW
	c.terminal.show(terminal)
	preview := i.visible.Get() && s.tab == InspectorTabs.PREVIEW
	i.details.Set(!terminal && !preview)
	if !preview {
		c.preview.shown.Set(false)
	}
	if c.mark.owner == "inspect-body" && (!i.visible.Get() || terminal || preview) {
		c.mark.clear()
	}
	processes := s.tab == InspectorTabs.PROCESSES
	c.syncProcesses(processes)
	if !i.visible.Get() {
		i.clearBatch()
		return
	}
	i.canGoBack.Set(len(s.trail) > 0)
	defer func() { s.presented = s.visit() }()
	browse := s.tab == InspectorTabs.REVIEW || s.tab == InspectorTabs.AGENTS || s.tab == InspectorTabs.CATALOG || s.tab == InspectorTabs.GIT
	i.directory.visible.Set(browse)
	if !browse {
		i.showList.Set(false)
	}
	i.gitVisible.Set(s.tab == InspectorTabs.GIT)
	plan := s.tab == InspectorTabs.PLAN
	c.syncPlanControls(t, s.planFilter, plan)
	tools := !browse && !files && !processes && !plan && !terminal && !preview
	i.showRecap.Set(t.Len() > 0 && (s.tab == InspectorTabs.LIVE || files || s.tab == InspectorTabs.REVIEW && !s.filter.summary))
	if tools {
		for _, tab := range []InspectorTab{InspectorTabs.OUTPUT, InspectorTabs.INPUT, InspectorTabs.RAW} {
			button, _ := i.ui.Lookup(tab.widgetID())
			button.Variant = f.Ghost
			if s.tab == tab || tab == InspectorTabs.OUTPUT && s.tab == InspectorTabs.LIVE {
				button.Variant = f.Secondary
			}
		}
	}
	// A pinned control can be the only call; controls don't advance LatestCall.
	i.tool.Set(tools && (s.pinned != 0 || t.LatestCall() != 0))
	i.files.Set(files && t.FileCount() > 0)
	gitFiles := s.tab == InspectorTabs.GIT && !i.comparing && len(i.entries) > 0
	i.canToggle.Set(i.files.Get() || gitFiles)
	i.showTree.Set(i.canToggle.Get() && !s.treeHidden)
	reader, _ := i.ui.Lookup("inspector-reader")
	reader.Flex.Direction = f.Column
	if i.showTree.Get() {
		reader.Flex.Direction = f.Row
		i.paths.Root().Flex.Width = f.Px(c.fileRailWidth())
	}
	if files {
		for _, tab := range []InspectorTab{InspectorTabs.DIFF, InspectorTabs.FILE} {
			widget, _ := i.ui.Lookup(tab.widgetID())
			widget.Variant = f.Ghost
			if s.tab == tab || s.tab == InspectorTabs.CHANGES && tab == InspectorTabs.DIFF {
				widget.Variant = f.Secondary
			}
		}
	}
	i.processes.Set(processes)
	if !tools {
		i.clearBatch()
	}
	i.changes.Set(countedTab("Changes", t.FileCount()))
	planIDs, rev, failed := t.PlanActivity()
	if failed {
		i.planLabel.Set("Plan !")
	} else {
		i.planLabel.Set("Plan")
	}
	active := s.tab
	switch {
	case files:
		active = InspectorTabs.CHANGES
	case tools:
		active = InspectorTabs.LIVE
	}
	// Offer the second row when it has live work or contains the current view.
	// A manual choice belongs to this session and survives subsequent polls.
	secondary := processes || preview || terminal || active == InspectorTabs.REVIEW || active == InspectorTabs.CATALOG
	available := secondary || s.activity.jobs > 0 || s.page.candidate() != ""
	i.moreTools.Set(s.toolsPinned || available && !s.toolsHidden)
	i.showJobs.Set(s.activity.jobs > 0 && !i.moreTools.Get() && !processes)
	more, _ := i.ui.Lookup("inspector-tools")
	more.Variant = f.Ghost
	more.Tooltip = "More tools"
	if i.moreTools.Get() {
		more.Variant = f.Secondary
		more.Tooltip = "Fewer tools"
	}
	for _, tab := range []InspectorTab{InspectorTabs.AGENTS, InspectorTabs.REVIEW, InspectorTabs.CATALOG, InspectorTabs.GIT, InspectorTabs.LIVE, InspectorTabs.PLAN, InspectorTabs.CHANGES, InspectorTabs.PROCESSES, InspectorTabs.TERMINALVIEW, InspectorTabs.PREVIEW} {
		if widget, ok := i.ui.Lookup(tab.widgetID()); ok {
			widget.Variant, widget.AccentColor = f.Ghost, steel
			if tab == active {
				widget.Variant = f.Secondary
			}
			if tab == InspectorTabs.PLAN && failed {
				widget.AccentColor = salmon
			}
			if tab == InspectorTabs.PROCESSES && s.failedProcess != "" {
				widget.AccentColor = salmon
			}
		}
	}
	if terminal || preview {
		return
	}
	columns := c.toolDetailColumns()
	d := detailRows{columns: columns}
	key := detailKey{session: c.current, columns: columns, tab: s.tab}
	var heading string
	followActivity := false
	switch {
	case browse:
		heading = c.directoryDetail(&d)
		// A different run or Git entry starts at the top, but live updates
		// to the same item must not move the reader or clear a selection.
		switch s.tab {
		case InspectorTabs.AGENTS:
			key.status = i.activeRun.ID
		case InspectorTabs.GIT:
			key.id, key.status = i.gitReview.selected, heading
		}
	case processes:
		c.syncProcessDetail(key)
		return
	case plan:
		heading = "plan"
		key.revision, key.status = rev, string(s.planFilter)
		if i.cache == key {
			return
		}
		d.plan(t, s.planFilter, planIDs)
	case files:
		n := t.FileCount()
		heading = "changes"
		if n == 0 {
			d.add("no recorded file changes.", muted, false)
		} else {
			var change session.Change
			change, key.id, heading = c.syncChanges()
			key.status = heading
			key.body = change.Diff
			if s.tab == InspectorTabs.FILE {
				key.body = change.File
			}
			if i.cache == key {
				return
			}
			path := strings.ToLower(change.Path)
			if s.tab != InspectorTabs.FILE {
				d.patch(key.body)
			} else if strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".markdown") {
				d.markdown(key.body)
			} else {
				for row := range strings.SplitSeq(key.body, "\n") {
					d.add(row, ink, false)
				}
			}
		}
	default:
		id := c.syncBatch()
		i.review.Set(id != 0 && t.Tool(id).ChangeMessage != 0)
		i.logs.Set(id != 0 && t.Tool(id).Process != "")
		if id == 0 {
			heading = agentHeading(t)
			d.add("Tool calls will appear here.", muted, false)
		} else {
			call := t.Tool(id)
			status := callStatus(call)
			output := call.Output
			key.id, key.revision = id, call.Revision
			if group := i.groups[id]; group.Header && call.Name == "program" && group.Group == id {
				status = group.outcome()
				key.status = status
			}
			if call.Process != "" && s.tab != InspectorTabs.INPUT {
				var tail bool
				output, status, tail = s.tail.Read(t, call.Process)
				i.poll = i.poll || tail
				i.next = time.Now().Add(150 * time.Millisecond)
				key.status, key.body = status, output
			}
			heading = fmt.Sprintf("%s  ·  %s  ·  #%d", friendlyName(call.Name), status, id)
			if call.Done && call.Process == "" && call.Duration > 0 {
				heading += "  ·  " + platformruntime.FormatDuration(call.Duration)
			}
			d.tool(call, s.tab, output)
			// Check the old extent before SetCount grows it. A reader who
			// scrolled up, selected text or pinned a call keeps their place.
			selecting := c.mark.owner == "inspect-body" && (c.mark.dragging || c.mark.available.Get())
			followActivity = s.pinned == 0 && s.tab != InspectorTabs.INPUT && !selecting &&
				(i.cache.tab != s.tab || atProcessEnd(i.view.Root())) &&
				(i.cache.tab != s.tab || i.cache.id != id || i.view.Count() != len(d.rows))
		}
	}
	i.rows = d.rows
	i.view.SetCount(len(d.rows))
	resetDetail := files || plan || i.cache.tab == InspectorTabs.PLAN || s.tab == InspectorTabs.AGENTS || s.tab == InspectorTabs.GIT
	if resetDetail && (i.cache.session != key.session || i.cache.tab != key.tab || i.cache.id != key.id || i.cache.status != key.status) {
		i.view.Reveal(0)
		if c.mark.owner == "inspect-body" {
			c.mark.clear()
		}
	}
	if followActivity {
		i.outputScroll.follow(i.view)
	}
	i.heading.Set(heading)
	i.cache = key
}
func (c *chats) activateLine(index int) {
	if index < 0 || index >= len(c.lines) {
		return
	}
	s := &c.items[c.current]
	l := c.lines[index]
	if l.imageRow != 0 {
		l.call = c.image.source.call
	}
	switch {
	case l.attachPreview:
		c.attachImages(c.inspector.ui, imageInput{name: c.image.source.path, data: c.image.result.png})
	case l.controlID != 0:
		c.pinCall(l.controlID)
	case l.agentLink != "":
		s.agentID = l.agentLink
		c.inspectTab(InspectorTabs.AGENTS)
		c.focusRun(l.agentLink)
	case l.fold != 0:
		c.toggleFold(l.fold, l.foldOpen)
	case l.call != 0:
		// Disclosure never steals a pinned inspector or closes a preview.
		if l.groupHeader {
			if s.disclosed == nil {
				s.disclosed = make(map[int]bool)
			}
			s.disclosed[l.call] = !s.groupOpen(c.inspector.groups[l.call])
		} else if l.section != "" {
			c.pinCall(l.call)
			return
		} else {
			if s.expanded == nil {
				s.expanded = make(map[int]bool)
			}
			call := s.thread.Tool(l.call)
			open := disclosure(s.expanded, l.call, callFailed(call))
			// No inline content to unfold: go straight to the recorded details.
			if call.Done && call.ChangeMessage == 0 && call.Kind != session.ActivityImage && inlineOutput(call) == "" {
				c.pinCall(l.call)
				return
			}
			if call.Kind == session.ActivityImage && !open && !callFailed(call) {
				// Bound decoded image memory to one disclosure per conversation.
				for other, open := range s.expanded {
					if open && s.thread.Tool(other).Kind == session.ActivityImage {
						delete(s.expanded, other)
					}
				}
			}
			s.expanded[l.call] = !open
		}
		c.committed = -1
		c.refresh(false)
	case l.diffMessage != 0:
		c.openRecorded(l.diffMessage-1, InspectorTabs.DIFF)
	}
}

// Open the immutable revision associated with the selected occurrence. The
// Changes list remains a separate, latest-per-path view.
func (c *chats) openRecorded(message int, tab InspectorTab) {
	s := &c.items[c.current]
	s.recordedMessage = message + 1
	c.revealChange(s.selectedFile())
	c.inspectTab(tab)
}

func (c *chats) pinCall(id int) {
	s := &c.items[c.current]
	if s.tab != InspectorTabs.OUTPUT || s.pinned != id {
		c.rememberInspector()
	}
	s.pinned, s.heldAt, s.tab = id, s.thread.LatestCall(), InspectorTabs.OUTPUT
	c.cues.pinned = c.startCue()
	if !c.inspector.visible.Get() {
		c.showInspector(true)
	} else {
		c.syncInspector()
	}
}

func (c *chats) toolRow(l line) string {
	s := &c.items[c.current]
	call := s.thread.Tool(l.call)
	columns := max(14, c.columns-2)
	if l.section != "" {
		return ansi.Truncate("    "+strings.Join(strings.Fields(outputSummary(call)), " "), columns, "…")
	}
	title, status := summary(call), callStatus(call)
	open := disclosure(s.expanded, l.call, callFailed(call))
	if l.groupHeader {
		group := c.inspector.groups[l.call]
		title, status, open = group.Summary, group.outcome(), s.groupOpen(group)
	}
	mark := "▸ "
	if open {
		mark = "▾ "
	}
	if !l.groupHeader {
		if l.group != 0 {
			mark = callIndent(call) + mark
		}
		if call.Kind == session.ActivityEdit || call.Kind == session.ActivityImage || call.ChangeMessage != 0 || (!open && l.group == 0) {
			mark += activityIcon(call.Kind) + " "
		}
	}
	if call.ChangeMessage != 0 {
		title += "  ·  diff"
	}
	suffix := " · " + status
	if call.Done && call.Duration > 0 {
		suffix += " · " + platformruntime.FormatDuration(call.Duration)
	}
	return mark + ansi.Truncate(strings.Join(strings.Fields(title), " "), max(3, columns-ansi.StringWidth(mark+suffix)), "…") + suffix
}

func callIndent(call session.Call) string {
	return strings.Repeat("  ", min(4, max(1, call.Depth)))
}

func activityIcon(kind session.ActivityKind) string {
	switch kind {
	case session.ActivityAgent:
		return "◎"
	case session.ActivityControl:
		return "⋯"
	case session.ActivityBatch:
		return "▤"
	case session.ActivityRead:
		return "◉"
	case session.ActivitySearch:
		return "⌕"
	case session.ActivityList:
		return "≡"
	case session.ActivityShell:
		return "›_"
	case session.ActivityImage:
		return "▧"
	case session.ActivityEdit:
		return "✎"
	case session.ActivityPlan:
		return "☷"
	case session.ActivityProcess:
		return "↗"
	case session.ActivityMCP:
		return "◇"
	default:
		return "•"
	}
}

func (c *chats) rowLabel(index int) string {
	l := c.lines[index]
	if l.call != 0 {
		return c.toolRow(l)
	}
	if l.diffMessage != 0 {
		return viewDiffLabel + " for " + l.path
	}
	return l.text
}
