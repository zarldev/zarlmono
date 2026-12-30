package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

type conversation struct {
	images                        imageDraft
	binding                       workspaceBinding
	display                       activityDisplay
	thread                        session.Thread
	title, draft                  string
	named, pendingName, nameError bool
	sourceID                      string
	missingRecord                 string // Retain the recovery link if the vault is temporarily unavailable.
	unread                        bool
	settledAt                     time.Time
	activity                      sessionActivity
	jobsDue                       time.Time
	failedProcess                 string
	failedCall                    int
	reader                        readingState
	trail                         []inspectorVisit
	presented                     inspectorVisit
	inspection
	queueID int
	page    previewSource
}

// All mutable display state belongs to the view thread. An in-flight turn
// stays attached to its originating session, even while another is visible.
type chats struct {
	rename renameSession
	sessionTabs
	shutdownState shutdownState
	recovery      windowRecovery
	alerts        backgroundAlerts
	usage         usageDisplay
	photos        imageTray
	image         inlineImage
	workspaces    workspaceDialog
	modelPicker
	composerActivity
	paneSizing
	slashSuggestions
	modeName                          *f.Property[string]
	modeReady                         *f.Property[bool]
	toolViewLabel                     *f.Property[string]
	launch                            session.Launch
	model, activeModel                *f.Property[string]
	settings                          settingsView
	zoom                              desktopZoom
	items                             []conversation
	current                           int
	stream                            replyDisplay
	cues                              feedback
	latest                            *f.Property[bool]
	list, document                    *f.VirtualList
	lines                             []line
	columns, committed, boundary      int
	openCalls                         int
	messages                          map[int][]line
	draft, status, title, elapsed     *f.Property[string]
	canSend, canStop, canRetry, empty *f.Property[bool]
	width                             int
	compact, wideHidden               bool
	sidebar, palette                  *f.Property[bool]
	sessionCount                      *f.Property[string]
	inspector                         inspector
	tray                              steerTray
	terminal                          terminalDock
	startPage                         startPage
	mark                              textRange
	preview                           previewDock
	commandRegistry                   *command.Registry
	actions                           []workbenchAction
	slashSeed                         string
}

// NewSessions hosts a separate zarlcode LiveRunner for each desktop session.
func NewSessions(launch session.Launch, model, fontPath string) (*window.View, error) {
	return NewSessionsWithShutdown(launch, model, fontPath, nil)
}

// NewSessionsWithShutdown attaches the host's close gate to a session view.
func NewSessionsWithShutdown(launch session.Launch, model, fontPath string, gate *ShutdownGate) (*window.View, error) {
	return newSessions(launch, model, fontPath, "", false, gate)
}

func newSessions(launch session.Launch, model, fontPath, preferencePath string, skip bool, gate *ShutdownGate) (*window.View, error) {
	registry := command.NewRegistry()
	if launch.Platform != nil && launch.Platform.Commands != nil {
		registry = launch.Platform.Commands
	}
	c := &chats{launch: launch, model: f.NewProperty(model), activeModel: f.NewProperty(model), settings: newSettingsView(), items: []conversation{{title: "New session"}},
		inspector: newInspector(), tray: newTray(), commandRegistry: registry,
		startPage: newStart(preferencePath),
		sidebar:   f.NewProperty(true), palette: f.NewProperty(false),
		sessionCount: f.NewProperty("01"),
		columns:      80, draft: f.NewProperty(""), status: f.NewProperty("ready"), title: f.NewProperty("New session"),
		canSend: f.NewProperty(true), canStop: f.NewProperty(false), canRetry: f.NewProperty(false), empty: f.NewProperty(true)}
	c.open = []int{0}
	c.workspaces.base = launch
	c.workspaces.registry = registry
	c.items[0].binding = workspaceBinding{root: launch.Root, readOnly: launch.ReadOnly}
	if err := c.initCommands(); err != nil {
		return nil, fmt.Errorf("initialize commands: %w", err)
	}
	c.elapsed = f.NewProperty("")
	c.mark.available = f.NewProperty(false)
	v := &window.View{UI: f.NewUI(), Theme: carbonCopy()}
	if fontPath != "" {
		font, err := os.ReadFile(fontPath)
		if err != nil {
			v.UI.Close()
			return nil, fmt.Errorf("load mono font: %w", err)
		}
		v.MonoFontData = font
	}
	c.zoom = newDesktopZoom(preferencePath)
	root := c.layout(v.UI).Width(f.Percent(100)).Height(f.Percent(100))
	if err := v.UI.AddTree(root); err != nil {
		v.UI.Close()
		return nil, fmt.Errorf("mount sessions: %w", err)
	}
	c.initDividers(v.UI)
	c.bindCues(v.UI)
	bindCachedIcons(v.UI)
	c.selectable(v.UI, c.document, "conversation", conversationTextInset)
	c.selectable(v.UI, c.inspector.view, "inspect-body", detailTextInset)
	c.list.Select(0)
	c.initStart(v.UI, skip)
	c.initRecovery(v.UI)
	if gate != nil {
		c.bindShutdown(v, gate)
	}
	var lastScale float64
	var lastPanelWidth int
	c.zoom.relayout = func() {
		width, height := c.zoom.dimensions(v.UI)
		c.viewportChanged = c.width != c.zoom.width || lastScale != v.UI.TextScale()
		defer func() { c.viewportChanged = false }()
		c.width = c.zoom.width
		wideSettings := width >= 900 && height >= 680
		c.settings.wide.Set(wideSettings)
		c.settings.narrow.Set(!wideSettings)
		if narrow := width < 1000; narrow != c.inspector.narrow {
			c.inspector.narrow = narrow
			c.showInspector(!narrow && !c.inspector.hidden)
		}
		if compact := width < 850; compact != c.compact {
			c.compact = compact
			c.showSidebar(!compact && !c.wideHidden)
		} else {
			c.reflow()
		}
		c.layoutDividers()
		if next, w := v.UI.TextScale(), c.inspectorWidth(); next != lastScale || w != lastPanelWidth {
			if scroll, ok := v.UI.Lookup("settings-scroll"); ok && next != lastScale {
				scroll.ContentHeight = c.settings.contentHeight * next
			}
			lastScale, lastPanelWidth = next, w
			c.syncInspector()
		}
	}
	v.Layout = func(width, height int) error {
		c.zoom.width, c.zoom.height = width, height
		c.zoom.relayout()
		return nil
	}
	v.Update = func() bool {
		activityChanged := c.settleActivity()
		workspaceChanged := c.pollWorkspace(v.UI)
		modelChanged := c.pollModel(v.UI)
		inventoryChanged := c.pollInventory()
		suggestionsChanged := c.syncSuggestions(v.UI)
		gitChanged := c.pollGit()
		terminalChanged := c.terminal.poll(v.UI)
		resumed := c.pollResume(v.UI)
		protectionChanged := c.pollProtection(v.UI)
		threadChanged := c.update()
		alertsChanged := c.pollAlerts()
		controlChanged := c.pollProcessControl()
		recoveryChanged := c.pollRecovery()
		imageChanged := c.pollImage()
		now := time.Now()
		paneChanged := c.sliding()
		if paneChanged {
			c.stepPanes()
		}
		feedbackChanged := c.tickFeedback(now)
		latestChanged := c.tickLatest()
		processChanged := c.tickProcessView()
		timelineChanged := c.tickTimeline(now)
		return c.tickWorkingTime() || feedbackChanged || latestChanged || processChanged || timelineChanged || paneChanged ||
			controlChanged || recoveryChanged || imageChanged || threadChanged || workspaceChanged || modelChanged || suggestionsChanged ||
			inventoryChanged || gitChanged || terminalChanged || resumed || protectionChanged || activityChanged || alertsChanged
	}
	v.NextUpdate = func() time.Duration {
		if c.inspector.outputScroll.pending || c.inspector.batchScroll.pending || c.processControlBusy() || c.alerts.delivery.Pending() {
			return 16 * time.Millisecond
		}
		if c.items[c.current].images.pending || c.image.pending != nil || c.workspaces.pending != nil || c.modelPending() || c.startPage.result != nil || c.settings.migration.result != nil || c.inspector.gitReview.pending != nil || c.inspector.inventory.pending != nil {
			return 16 * time.Millisecond
		}
		if c.anyBusy() || c.sliding() || !c.cues.until.IsZero() || len(c.cues.toolWaves) > 0 || c.cues.queueUntil > 0 {
			return 16 * time.Millisecond
		}
		if c.terminal.active() {
			return 33 * time.Millisecond
		}
		next := c.cues.copyUntil
		if due := c.recovery.due; !due.IsZero() && (next.IsZero() || due.Before(next)) {
			next = due
		}
		if c.inspector.poll && (next.IsZero() || c.inspector.next.Before(next)) {
			next = c.inspector.next
		}
		for _, slot := range c.open {
			due := c.items[slot].jobsDue
			if slot != c.current && !due.IsZero() && (next.IsZero() || due.Before(next)) {
				next = due
			}
		}
		if next.IsZero() {
			return -1
		}
		return max(0, time.Until(next))
	}
	v.Close = func() {
		c.detachShutdown()
		c.alerts.delivery.Close()
		c.closeRecovery()
		// Signal all runners before waiting on any one of them.
		for _, i := range c.open {
			c.items[i].thread.Stop()
		}
		c.closeProcessControl()
		c.modelPicker.close()
		c.startPage.close()
		c.workspaces.close()
		c.settings.migration.close()
		c.inspector.inventory.close()
		c.inspector.gitReview.stop()
		c.image.close()
		c.terminal.close()
		for _, i := range c.open {
			c.items[i].thread.Close()
		}
	}
	v.UI.OnKey = func(k f.Key, mod f.Modifiers) bool {
		if c.shutdownPending() || c.recovery.dialog.Get() || c.inspector.processControl.open.Get() || c.usage.open.Get() {
			return false
		}
		if c.rename.shown.Get() {
			if k == f.KeyEnter && v.UI.Focused() == "session-name" {
				c.applyRename(v.UI)
				return true
			}
			return false
		}
		if c.confirm.Get() || c.tray.editing.Get() || c.palette.Get() {
			return false
		}
		if c.workspaces.shown.Get() {
			return c.workspaceKey(v.UI, k)
		}
		if c.modelPicker.shown.Get() {
			return c.modelKey(v.UI, k, mod)
		}
		if c.zoom.key(v.UI, k, mod) || c.settingsKey(v.UI, k, mod) {
			return true
		}
		if c.settings.shown.Get() {
			return false
		}
		if c.startPage.shown.Get() {
			return c.pickerKey(v.UI, k, mod)
		}
		if c.suggestionKey(v.UI, k, mod) {
			return true
		}
		if k == f.KeyEnter && v.UI.Focused() == "preview-url" {
			c.openPage(v.UI)
			return true
		}
		if c.terminalKey(v.UI, k, mod) {
			return true
		}
		if k == f.KeyTab && mod == (f.Modifiers{}) && v.UI.Focused() == "draft" && c.completeSlash(v.UI) {
			return true
		}
		if c.commandKey(v.UI, k, mod) {
			return true
		}
		switch {
		case k == f.KeyEscape && c.items[c.current].thread.Busy():
			c.stop()
			return true
		case k == f.KeyEnter && !mod.Shift && !mod.Alt && v.UI.Focused() == "draft":
			c.send(v.UI)
			return true
		}
		return false
	}
	return v, nil
}

const conversationRowHeight = 24

func (c *chats) layout(u *f.UI) f.Element {
	header := c.sessionHeader(u)
	hint := "Ask zarlcode to inspect or change this workspace."
	c.latest = f.NewProperty(false)
	timeline := f.NewVirtualList(f.VirtualListOptions{RowHeight: conversationRowHeight, FontFamily: f.MonospaceFont,
		AccessibleLabel: c.rowLabel, Paint: c.paintLine, OnActivate: c.activateLine,
		OnKey: func(index int, key f.Key, _ f.Modifiers) bool {
			if key != f.KeyRight || index < 0 || index >= len(c.lines) || c.lines[index].call == 0 {
				return false
			}
			c.pinCall(c.lines[index].call)
			return true
		},
	}).ID("conversation").Into(&c.document).Basis(f.Px(0)).Grow(1).
		OnScroll(func(f.ScrollOffset) { c.tickLatest() })
	// Anchor to the transcript, not the window: follow the right scrollbar
	// as either sidebar opens, without taking space from the conversation.
	transcript := f.FlexColumn(timeline,
		iconAction("jump-latest", "Jump to bottom", lucide.ArrowDown, c.jumpToLatest).
			Variant(f.Secondary).Size(32, 32).BindVisible(c.latest).
			Absolute(f.Length{}, f.Px(spaceMD), f.Px(spaceSM), f.Length{}),
	).Basis(f.Px(0)).Grow(1).MinHeight(f.Px(0))
	main := f.FlexColumn(
		chromeText(hint, muted).FontSize(titleSize).BindVisible(c.empty), transcript,
		rule(), c.queueBar(), c.suggestionView(u), c.imageBar(u), c.agentStatusRow(),
		f.Textarea().ID("draft").AccessibleName("Message").Placeholder("Write a message…  / for commands").BindValue(c.draft).Fluid().Height(f.TextPx(88)).NoShrink(),
		f.FlexRow(iconAction("attach-image", c.commandHint("draft.image", "Attach images"), lucide.ImagePlus, func() { c.chooseImages(u) }).BindEnabled(c.photos.editable),
			iconAction("paste-image", "Paste image from clipboard", lucide.ClipboardPaste, func() { c.pasteImage(u) }).BindEnabled(c.photos.editable),
			space(),
			f.Button("Retry").ID("retry").Variant(f.Outline).BindVisible(c.canRetry).OnClick(func() {
				if c.allowTurn(c.current) && c.items[c.current].thread.Retry(context.Background(), c.currentLaunch()) {
					c.refresh(true)
				}
			}),
			f.Button("Stop").ID("stop").Variant(f.Outline).WithTooltip("Stop this turn · Esc").BindVisible(c.canStop).OnClick(c.stop),
			f.Button("Send").ID("send").WithTooltip("Enter to submit · Shift+Enter for a new line").BindText(c.tray.submit).
				BindEnabled(c.canSend).OnClick(func() { c.send(u) }).NoShrink(),
		).ID("draft-actions").Align(f.AlignCenter).Gap(spaceSM).NoShrink(),
	).Gap(spaceSM).Padding(spaceMD, spaceLG).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0))
	body := f.FlexRow(c.sessionList(u), c.sidebarDivider(), c.dropTarget(u, main).BindVisible(c.inspector.showChat), c.inspectorDivider(), c.inspectorPane(u)).Grow(1).Basis(f.Px(0))
	work := f.FlexColumn(header, rule(), body, rule(), c.footer()).ID("workbench").Grow(1).Basis(f.Px(0)).BindVisible(c.startPage.work)
	return f.FlexColumn(scaleRenderer(u), c.startView(u), work, c.settingsLayout(u), c.commandDialog(u), c.queueDialog(), c.modelPickerView(u),
		c.workspacePicker(u), c.closeSessionDialog(u), c.renameDialog(u), c.recoveryDialog(u), c.usageDialog(),
		c.processControlDialog(u), c.shutdownDialog(u)).Background(f.Solid(carbon))
}

func (c *chats) switchTo(u *f.UI, index int) {
	if index == c.current {
		return
	}
	c.saveReading()
	u.Blur()
	c.items[c.current].draft = c.draft.Get()
	previous := c.currentLaunch()
	// Tool and file indices belong to the old thread. Detach them before
	// switching workspace widgets, which can publish accessibility immediately.
	c.image.selectSource(imageSource{})
	c.inspector.clearBatch()
	c.inspector.groups = nil
	c.inspector.paths.SetCount(0)
	c.document.SetCount(0)
	if !c.cues.copyUntil.IsZero() {
		c.resetCopy()
	}
	c.cues = feedback{}
	c.latest.Set(false)
	c.clearAction()
	c.current = index
	// Resume tracking live calls, without replaying old completions.
	t := &c.items[index].thread
	_, open := t.RunningCall()
	for id := t.CallCount(); id > 0 && open > 0; id-- {
		if !t.Tool(id).Done {
			c.cues.pending = append(c.cues.pending, id)
			open--
		}
	}
	main, _ := u.Lookup("composer-area")
	c.bindNativeDrop(u, f.Element{Widget: main})
	c.activateWorkspace(previous)
	c.items[index].unread = false
	c.draft.Set(c.items[index].draft)
	c.rebuild()
	c.restoreReading(true)
}

func (c *chats) send(u *f.UI) {
	prompt := c.draft.Get()
	if c.slashCommand(u, strings.TrimSpace(prompt)) {
		return
	}
	if strings.HasPrefix(prompt, "/") {
		if split := strings.IndexAny(prompt, " \t\r\n"); split > 0 {
			if skill, ok := c.skillBySlash(prompt[:split]); ok {
				prompt = profileDraft(skill) + strings.TrimLeft(prompt[split:], " \t\r\n")
			}
		}
	}
	var sent bool
	if c.items[c.current].images.active() {
		sent = c.sendImages(prompt)
	} else {
		sent = c.submit(prompt)
	}
	if sent {
		u.Blur()
		c.draft.Set("")
		u.Post(func() { u.FocusWidget("draft") })
	}
}

func (c *chats) start(prompt string) bool {
	s := &c.items[c.current]
	first := s.thread.Len() == 0
	if !c.allowTurn(c.current) || !s.thread.Send(context.Background(), c.currentLaunch(), prompt) {
		return false
	}
	if first {
		s.titleFromPrompt(prompt)
	}
	c.refresh(true)
	return true
}

func (c *chats) stop() {
	c.items[c.current].thread.Stop()
	c.refresh(false)
}

func (c *chats) anyBusy() bool {
	for _, i := range c.open {
		if c.items[i].thread.Busy() {
			return true
		}
	}
	return false
}

// Each runner gets one bounded drain every frame. Selection affects only
// presentation, not admission, cancellation or promotion of queued prompts.
func (c *chats) update() bool {
	c.rememberFocus()
	var redraw, refresh, backgroundSettled bool
	now := time.Now()
	for _, i := range c.open {
		item := &c.items[i]
		t := &item.thread
		watch := c.alerts.enabled && i != c.current && !c.shutdownPending()
		hadIssue := watch && item.needsAttention()
		if i != c.current && !item.jobsDue.IsZero() && !now.Before(item.jobsDue) {
			before := item.activity.jobs
			item.countJobs(t.Processes())
			if watch {
				c.alertIfNew(i, hadIssue, now)
			}
			redraw = redraw || before != item.activity.jobs
		}
		if !t.Busy() {
			continue
		}
		beforeCalls := t.CallCount()
		changed, textOnly := t.PollFrame()
		if !changed {
			continue
		}
		if i == c.current && !textOnly {
			c.trackCompletions(beforeCalls)
		}
		if !t.Busy() {
			item.failedCall = item.settledFailure()
		}
		if !t.Busy() && item.pendingName {
			c.finishRename(i)
		}
		if !c.shutdownPending() && !t.Busy() && t.FailedPrompt() == "" && len(t.Queued()) > 0 && c.allowTurn(i) {
			if t.Promote(context.Background(), c.launchFor(i)) && i == c.current {
				c.cues.promoted = c.startCue()
			}
		}
		if i == c.current {
			refresh = !textOnly
		} else if !t.Busy() {
			item.unread = true
			item.settledAt = c.startCue()
			backgroundSettled = true
		}
		if !textOnly || item.activity.waiting {
			before := item.activity
			if i != c.current && !textOnly {
				item.countJobs(t.Processes())
				item.activity.queued = len(t.Queued())
			}
			item.syncTurnActivity()
			redraw = redraw || before != item.activity
			if watch {
				c.alertIfNew(i, hadIssue, now)
			}
		}
	}
	if refresh {
		c.refresh(false)
		if c.startPage.shown.Get() {
			c.refreshPicker()
		}
		return true
	}
	if backgroundSettled {
		c.controls()
		redraw = true
	}
	if c.inspector.poll && !time.Now().Before(c.inspector.next) {
		c.syncInspector()
		redraw = true
	}
	if redraw && c.startPage.shown.Get() {
		c.refreshPicker()
	}
	if c.streamFrame() {
		redraw = true
	}
	return redraw
}

func (c *chats) controls() {
	s := &c.items[c.current]
	s.syncTurnActivity()
	c.toolViewLabel.Set(s.display.view.label())
	state := s.thread.Status()
	if live, n := s.thread.RunningCall(); n > 0 && state == "running" {
		state = workingAction(live, n, c.columns)
	} else if state == "running" {
		if s.thread.Reply() != "" {
			state = "writing reply"
		} else {
			state = "waiting for provider"
		}
	}
	c.syncModel()
	c.modeControl()
	c.syncUsage()
	if !s.thread.Busy() && s.thread.LastDuration() > 0 {
		c.elapsed.Set("Last turn · " + platformruntime.FormatDuration(s.thread.LastDuration()))
	} else {
		c.elapsed.Set("")
	}
	if s.binding.removed {
		state = "Worktree removed · transcript only"
	}
	if s.nameError && !s.thread.Busy() {
		state += " · name not saved"
	}
	c.showAction(state, s.thread.Status() == "running" && !s.binding.removed)
	c.syncProgress()
	c.title.Set(s.title)
	c.syncTray()
	c.syncImages()
	if s.images.active() {
		c.tray.submit.Set("Send")
		c.canSend.Set(!s.binding.removed && !s.images.pending && !s.thread.Busy() && len(s.thread.Queued()) == 0)
	} else {
		c.canSend.Set(!s.binding.removed && (!s.thread.Busy() || s.thread.CanQueue()))
	}
	c.canStop.Set(s.thread.Busy())
	c.canRetry.Set(!s.binding.removed && !s.thread.Busy() && s.thread.FailedPrompt() != "")
}

func (c *chats) rebuild() {
	c.mark.clear()
	c.committed, c.boundary = 0, 0
	c.messages = nil
	c.refresh(true)
}

// Structural changes commit the previous segment and must never wait for an
// animation. A session switch or reflow shows the latest text immediately.
func (c *chats) refresh(forceTail bool) {
	follow := c.followTail(forceTail)
	c.controls()
	t := &c.items[c.current].thread
	_, open := t.RunningCall()
	streaming := c.stream.parsed != 0
	historyChanged := c.committed != t.Len()
	rebuild := historyChanged || c.openCalls != open
	if rebuild {
		c.image.present = false
		c.projectHistory()
		if !c.image.present {
			c.image.selectSource(imageSource{})
		}
		c.committed, c.openCalls, c.boundary = t.Len(), open, len(c.lines)
	}
	// Preserve the reveal on a status update. A new history entry is a
	// boundary between replies, so commit its full Markdown immediately.
	if forceTail || historyChanged {
		c.stream = replyDisplay{}
		c.lines = c.lines[:c.boundary]
		if reply := t.Reply(); reply != "" {
			c.showReply(reply, forceTail)
		}
	} else if rebuild && streaming {
		c.renderReply()
	}
	c.syncInspector()
	c.publishLines(follow && (forceTail || len(c.lines) != c.document.Count()), streaming && !forceTail)
}

func (c *chats) projectHistory() {
	s := &c.items[c.current]
	t := &s.thread
	if c.messages == nil {
		c.messages = make(map[int][]line)
	}
	entries := make([]ActivityEntry, t.Len())
	for i := range entries {
		entries[i].Who, entries[i].Text = t.Message(i)
		if entries[i].Who == "tool" {
			entries[i].ID = t.CallAt(i)
			if entries[i].ID != 0 {
				entries[i].Call = t.Tool(entries[i].ID)
			}
		}
	}
	groups := GroupActivity(entries)
	// Chat and inspector share these rows, including restored groups whose
	// parent may no longer have a live Children list.
	c.inspector.groups = make(map[int]ActivityRow)
	for _, group := range groups {
		if !group.Header {
			continue
		}
		group.Summary = batchSummary(t, group)
		for _, id := range group.Members {
			c.inspector.groups[id] = group
		}
	}
	c.lines = c.lines[:0]
	linked := make(map[int]bool)
	var block, standaloneDiffs []int
	flushBlock := func() {
		c.renderBlock(block)
		block = block[:0]
		for _, message := range standaloneDiffs {
			c.addDiff(message)
		}
		standaloneDiffs = standaloneDiffs[:0]
	}
	for i, e := range entries {
		g := groups[i]
		switch e.Who {
		case "tool":
			if e.ID == 0 {
				continue
			}
			if e.Call.ChangeMessage != 0 {
				linked[e.Call.ChangeMessage] = true
			}
			if s.display.view != ToolViews.ORDERED {
				if showOperation(e.Call, c.inspector.groups[e.ID], e.ID) {
					block = append(block, e.ID)
				}
				continue
			}
			if child := c.inspector.groups[e.ID].singleOperation(t); child != 0 {
				if child != e.ID {
					continue
				}
				g = ActivityRow{}
			}
			if g.Group != 0 && !g.Header && !s.disclosed[g.Group] {
				continue
			}
			c.lines = append(c.lines, line{call: e.ID, group: g.Group, groupHeader: g.Header, code: true})
			if g.Header {
				if !s.disclosed[e.ID] || e.Call.Name != "bash" {
					continue
				}
				// The group row summarizes the run; show its first command too.
				c.lines = append(c.lines, line{call: e.ID, group: g.Group, code: true})
			}
			c.addCallDetails(e.ID, g.Group != 0)
		case "diff":
			// Unattributed diffs have no reliable parent. In grouped views,
			// keep them in the same message block outside any disclosure.
			if !linked[i] {
				if s.display.view == ToolViews.ORDERED {
					c.addDiff(i)
				} else {
					standaloneDiffs = append(standaloneDiffs, i)
				}
			}
		case "control failure":
			flushBlock()
			c.lines = append(c.lines, line{text: "Control failed · " + friendlyName(e.Text) + " · inspect", controlID: t.CallAt(i), heading: true, tint: salmon})
		default:
			flushBlock()
			if e.Who == "you" && len(c.lines) > 0 {
				last := c.lines[len(c.lines)-1]
				if last.call != 0 || last.fold != 0 || last.path != "" {
					c.lines = append(c.lines, line{})
				}
			}
			if cached, ok := c.messages[i]; ok {
				c.lines = append(c.lines, cached...)
			} else {
				start := len(c.lines)
				c.message(e.Who, e.Text)
				if n := t.ImageCountAt(i); n > 0 {
					c.lines = append(c.lines, line{text: fmt.Sprintf("▧  %d image%s attached", n, plural(n)), tint: steel, code: true})
				}
				// Only committed replies need a separator before the next entry.
				if e.Who == "zarlcode" {
					c.lines = append(c.lines, line{})
				}
				for j := start; j < len(c.lines); j++ {
					c.lines[j].message = i + 1
				}
				c.messages[i] = append([]line(nil), c.lines[start:]...)
			}
			if run, ok := t.ResultRun(i); ok {
				c.lines = append(c.lines, line{text: runLink(run), agentLink: run.ID, tint: steel, code: true})
				c.lines = append(c.lines, line{})
			}
		}
	}
	flushBlock()
}
