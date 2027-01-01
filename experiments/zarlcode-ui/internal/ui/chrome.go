package ui

import (
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

func iconAction(id, name string, icon lucide.Icon, click func()) f.Element {
	return f.NewButton(name, f.ButtonProps{
		Variant: f.Ghost, IconOnly: true, Icons: f.IconSlots{Leading: icon}, OnClick: click,
	}).ID(id).Small().Size(headerActionSize, headerActionSize).AccessibleName(name).WithTooltip(name).NoShrink()
}

const (
	headerActionSize  = 32
	compactActionSize = 28
	brandMarkSize     = 24
)

// The mark separates the leading navigation control from its context. It is
// paint, not part of the title, keyboard order or accessible name.
func topBar(id string, lead f.Element, context ...f.Element) f.Element {
	items := []f.Element{lead}
	if headerSlashes {
		items = append(items, f.NewCustom(paintHeaderMark).ID(id+"-mark").Size(22, 14).NoShrink())
	}
	return f.FlexRow(append(items, context...)...).ID(id).Align(f.AlignCenter).
		Padding(spaceSM, spaceMD).Gap(spaceSM).MinHeight(f.TextPx(56)).NoShrink().Background(f.Solid(raised))
}

func paintHeaderMark(r *f.Renderer, b f.Rect) {
	for n := range 3 {
		x := b.X + float64(n*6)
		r.Polygon([][2]float64{{x, b.Y + b.H}, {x + 7, b.Y}, {x + 9, b.Y}, {x + 2, b.Y + b.H}}, steel)
	}
}

func (c *chats) sessionHeader(u *f.UI) f.Element {
	copySelection := iconAction("copy-selection", "Copy selection", lucide.Copy, func() { c.copySelection(u) }).
		BindVisible(c.mark.available)
	return topBar("session-header",
		c.homeButton(u),
		iconAction("sidebar-toggle", c.commandHint("sidebar.toggle", "Toggle sessions"), lucide.PanelLeft, func() { c.toggleSidebar(u) }),
		iconAction("new", c.commandHint("session.new", "New session"), lucide.Plus, func() { c.newSession(u) }),
		f.FlexColumn(
			chromeHeading("").ID("title").BindText(c.title).Padding(0, spaceXS),
			c.workspaceButton(u),
		).ID("session-context").Gap(2).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0)),
		// Reserve the space without keeping an unavailable action in the tab order.
		f.FlexRow(copySelection).Size(headerActionSize, headerActionSize).NoShrink(),
		iconAction("commands", c.commandHint(paletteCommand, "Search sessions and commands"), lucide.Search, func() { c.commands(u) }),
		iconAction("inspector-toggle", c.commandHint("inspector.toggle", "Toggle inspector"), lucide.PanelRight, func() { c.showInspector(!c.inspector.visible.Get()) }),
		c.settingsButton(u, "settings"),
	)
}

func (c *chats) homeButton(u *f.UI) f.Element {
	const wordmarkSize = 16
	home := f.Button("zarlcode").ID("home").Variant(f.Ghost).FontSize(wordmarkSize).Weight(headingWeight).
		Width(f.TextPx(108)).MaxWidth(f.Px(305)).MinHeight(f.Px(headerActionSize)).Height(f.TextPx(headerActionSize)).NoShrink().
		WithTooltip(c.commandHint("session.recent", "Switch or resume sessions")).OnClick(func() { c.welcome(u, true) })
	home.Widget.PaintControl = func(r *f.Renderer, w *f.Widget, state f.ControlState) bool {
		b := w.Bounds
		r.Button(b, "", f.Ghost, state.State)
		mark := f.Rect{X: b.X + spaceXS, Y: b.Y + (b.H-brandMarkSize)/2, W: brandMarkSize, H: brandMarkSize}
		paintZarlcodeMark(r, mark)
		labelX := mark.X + mark.W + spaceXS
		r.DrawIconLabel(f.Rect{X: labelX, Y: b.Y, W: b.X + b.W - labelX - spaceXS, H: b.H},
			w.Text, f.IconSlots{}, f.TextProps{Size: wordmarkSize, Weight: headingWeight}, ink)
		return true
	}
	return home
}

const modeActionHint = "Switch Plan / Build for the next dispatch in this session"
const modeStatusID = "workflow-status"

// Operator changes are explicit and scoped to the current session. Never infer
// an applied policy from a request, a saved session or the app-wide settings.
func (c *chats) footer() f.Element {
	c.modeName = f.NewProperty("Mode")
	c.modeReady = f.NewProperty(false)
	modeStatus := chromeText("", muted).ID(modeStatusID).FontSize(metaSize).MinWidth(f.Px(0)).
		WithTooltipOptions(f.TooltipOptions{MaxWidth: 360})
	modeStatus.Widget.Hidden = true
	modeStatus.Widget.Accessibility = &f.AccessibilityOptions{Role: f.AccessibilityText}
	return f.FlexRow(
		f.Button("Mode").ID("workflow-mode").Small().FontSize(controlSize).Variant(f.Secondary).BindText(c.modeName).BindEnabled(c.modeReady).
			WithTooltip(modeActionHint).WithTooltipOptions(f.TooltipOptions{MaxWidth: 360}).OnClick(func() {
			c.items[c.current].thread.ToggleWorkflow()
			c.refresh(false)
		}).NoShrink(),
		modeStatus,
		f.Button("Switch model").ID("active-model").Small().Variant(f.Ghost).BindText(c.activeModel).
			TextAlign(f.TextAlignStart).Icon("chevron-down").WithTooltip("Switch model for this conversation · /model").
			OnClick(func() { c.openModelPicker(c.inspector.ui) }).FontSize(controlSize).MinWidth(f.Px(0)),
		space(),
		c.usageButton(),
		f.Button("Processes").ID("running-processes").Small().Variant(f.Secondary).FontSize(metaSize).
			BindVisible(c.inspector.showJobs).BindText(c.inspector.jobs).WithTooltip("Running processes in this session · open logs").
			OnClick(func() { c.inspectTab(InspectorTabs.PROCESSES) }).NoShrink(),
		label("", muted).ID("turn-duration").BindText(c.elapsed).FontSize(metaSize).NoShrink(),
	).ID("session-footer").Background(f.Solid(raised)).Padding(spaceXS, spaceMD).Gap(spaceSM).Align(f.AlignCenter).NoShrink()
}

func (c *chats) modeControl() {
	thread := &c.items[c.current].thread
	plan, known := thread.Workflow()
	mode := "Mode · auto"
	if known {
		mode = "Build"
		if plan {
			mode = "Plan"
		}
	}
	c.modeReady.Set(known)
	c.modeName.Set(mode)

	var status, detail string
	hint := modeActionHint
	if reason, byOperator, ok := thread.WorkflowFeedback(); ok {
		if byOperator {
			status = "Changed by you"
			detail = "You switched this session to " + mode + " mode."
		} else {
			status = "Changed by agent"
			detail = reason
		}
		if detail != "" {
			hint += " · " + detail
		}
	}
	u := c.inspector.ui
	control, _ := u.Lookup("workflow-mode")
	control.Tooltip = hint // Also available by keyboard focus on the mode control.
	feedback, _ := u.Lookup(modeStatusID)
	feedback.Text, feedback.Tooltip, feedback.Accessibility.Description = status, detail, detail
	feedback.Hidden = status == ""
}
