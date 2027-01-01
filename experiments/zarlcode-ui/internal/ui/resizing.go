package ui

import (
	"math"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

const (
	defaultSidebarWidth = 232
	minSidebarWidth     = 168
	minInspectorWidth   = 360
	minChatWidth        = 360
	paneDividerWidth    = 8
	paneResizeStep      = 16
)

// Preferences are independent of the width the current viewport can offer.
// Zero means the default for that pane and mode has not been overridden.
type paneSizing struct {
	sidebarPreferred, inspectorPreferred, expandedPreferred int
	sidebarGrip, inspectorGrip                              *f.Property[bool]
	sidebarWidget, inspectorWidget                          *f.Widget
	resizePending                                           bool
	left, right                                             paneSlide
	viewportChanged                                         bool
}

func (c *chats) sidebarWidth() int {
	preferred := c.sidebarPreferred
	if preferred == 0 {
		preferred = int(math.Round(defaultSidebarWidth * c.zoom.factor))
	}
	if c.width == 0 { // Initial tree, before the host reports its viewport.
		return preferred
	}
	return min(max(preferred, minSidebarWidth), c.sidebarWidthLimit())
}

func (c *chats) sidebarWidthLimit() int {
	limit := c.width - minChatWidth
	if c.sidebarDividerVisible() {
		limit -= paneDividerWidth
	}
	if c.inspectorDividerVisible() {
		limit -= minInspectorWidth + paneDividerWidth
	}
	return max(0, limit)
}

func (c *chats) sidebarDividerVisible() bool {
	return c.sidebar.Get() && c.inspector.showChat.Get() && !c.compact
}

func (c *chats) inspectorDividerVisible() bool {
	return c.inspector.visible.Get() && c.inspector.showChat.Get() && !c.inspector.narrow
}

func (c *chats) sidebarDivider() f.Element {
	c.sidebarGrip = f.NewProperty(true)
	return paneDivider("sidebar-divider", "Resize sessions sidebar", c.sidebarGrip)
}

func (c *chats) inspectorDivider() f.Element {
	c.inspectorGrip = f.NewProperty(true)
	return paneDivider("inspector-divider", "Resize inspector", c.inspectorGrip)
}

func paneDivider(id, name string, shown *f.Property[bool]) f.Element {
	e := f.Button("").ID(id).Variant(f.Ghost).Width(f.Px(paneDividerWidth)).NoShrink().Padding(0).
		AccessibleName(name).BindVisible(shown)
	cursor := f.CursorEWResize
	e.Widget.CursorOverride = &cursor
	e.Widget.Accessibility.Role = f.AccessibilitySeparator
	e.Widget.Accessibility.Description = "Use the Left and Right arrow keys to move the divider. Hold Shift for larger steps."
	e.Widget.PaintControl = func(r *f.Renderer, w *f.Widget, s f.ControlState) bool {
		b := w.Bounds
		if s.Focused {
			r.Fill(b, 0, graphite)
			r.Fill(f.Rect{X: b.X + b.W/2 - 1, Y: b.Y, W: 2, H: b.H}, 0, focus)
		} else if s.Hovered || s.Pressed {
			r.Fill(f.Rect{X: b.X + b.W/2 - 1, Y: b.Y, W: 2, H: b.H}, 0, steel)
		} else {
			r.Fill(f.Rect{X: b.X + b.W/2, Y: b.Y, W: 1, H: b.H}, 0, graphite)
		}
		return true
	}
	return e
}

// Keep an opening drawer at its full content width and slide it in from
// outside the window. Only the outer margin changes, not the wrap width of
// every label. Expanding an already visible inspector interpolates its width.
type paneSlide struct {
	from, current, target float64
	started, extent       float64
}

func (p *paneSlide) move(target float64, u *f.UI, immediate bool) {
	if immediate || u.ReducedMotion {
		p.extent = 0
		p.current = target
	}
	if p.target != target {
		// Retain the full width when reversing a partially open drawer.
		if p.target == 0 || target == 0 {
			p.extent = max(p.current, target, p.extent)
		}
		p.from, p.target, p.started = p.current, target, u.AnimationTime
	}
}

func (p *paneSlide) step(u *f.UI, w *f.Widget, margin *float64) {
	if p.current != p.target {
		timing := f.Transition{Duration: .2, Easing: f.EaseOut}
		progress, done := timing.Progress(u.AnimationTime - p.started)
		p.current = p.from + (p.target-p.from)*progress
		if done || u.ReducedMotion {
			p.current = p.target
		}
	}
	w.Hidden = p.current == 0 && p.target == 0
	w.Inert = p.target == 0
	if p.current == p.target {
		p.extent = 0
	}
	width := max(p.current, p.extent)
	w.Flex.Width = f.Px(width)
	*margin = p.current - width
}

func (c *chats) sliding() bool {
	return c.left.current != c.left.target || c.right.current != c.right.target
}

func (c *chats) stepPanes() {
	u := c.inspector.ui
	c.left.step(u, c.sidebarWidget, &c.sidebarWidget.Flex.Margin.Left)
	c.right.step(u, c.inspectorWidget, &c.inspectorWidget.Flex.Margin.Right)
}

func (c *chats) initDividers(u *f.UI) {
	c.sidebarWidget, _ = u.Lookup("sidebar")
	c.inspectorWidget, _ = u.Lookup("inspector")
	c.initDivider(u, "sidebar-divider", true)
	c.initDivider(u, "inspector-divider", false)
}

func (c *chats) layoutDividers() {
	left, right := 0.0, 0.0
	if c.sidebar.Get() {
		left = float64(c.sidebarWidth())
	}
	if c.inspector.visible.Get() {
		right = float64(c.inspectorWidth())
	}
	changed := c.right.target != right
	immediate := c.viewportChanged || c.width == 0
	c.left.move(left, c.inspector.ui, immediate || !c.inspector.showChat.Get())
	c.right.move(right, c.inspector.ui, immediate || c.inspector.narrow)
	c.stepPanes()
	c.sidebarGrip.Set(c.sidebarDividerVisible())
	c.inspectorGrip.Set(c.inspectorDividerVisible())
	if changed && right > 0 {
		c.syncInspector()
	}
}

func (c *chats) initDivider(u *f.UI, id string, sidebar bool) {
	w, _ := u.Lookup(id)
	width, available, direction := c.inspectorWidth, c.inspectorDividerVisible, -1
	if sidebar {
		width, available, direction = c.sidebarWidth, c.sidebarDividerVisible, 1
	}
	preferred := func() *int {
		if sidebar {
			return &c.sidebarPreferred
		}
		if c.inspector.wide {
			return &c.expandedPreferred
		}
		return &c.inspectorPreferred
	}
	var dragging bool
	var startX float64
	var startWidth, originalPreference int
	var dragPreference *int
	restore := func() {
		if *dragPreference != originalPreference {
			*dragPreference = originalPreference
			c.applyPaneResize(u)
		}
	}
	cancel := func() {
		if dragging {
			dragging = false
			restore()
		}
	}
	w.OnPointer = func(e f.PointerEvent) bool {
		// The divider itself moves, so widget-local coordinates cannot be used as
		// the drag distance. FluidUI keeps dispatching to it outside its bounds.
		x, _ := u.PointerPosition()
		switch e.Phase {
		case f.PointerPress:
			if available() {
				dragPreference = preferred()
				originalPreference = *dragPreference
				startX, startWidth, dragging = x, width(), true
			}
		case f.PointerMove, f.PointerRelease:
			if !dragging {
				break
			}
			if !available() || dragPreference != preferred() {
				cancel()
				break
			}
			if delta := int(math.Round(x - startX)); delta != 0 {
				c.resizePane(u, sidebar, dragPreference, startWidth+direction*delta)
			} else {
				restore()
			}
			if e.Phase == f.PointerRelease {
				dragging = false
			}
		case f.PointerCancel:
			cancel()
		}
		return true
	}
	w.OnKey = func(key f.Key, mod f.Modifiers) bool {
		if key == f.KeyEscape && dragging {
			cancel()
			return true
		}
		if !available() || mod.Alt || mod.Control || mod.Meta {
			return false
		}
		delta := paneResizeStep
		if mod.Shift {
			delta *= 3
		}
		switch key {
		case f.KeyLeft:
			delta = -delta
		case f.KeyRight:
		default:
			return false
		}
		if !dragging {
			c.resizePane(u, sidebar, preferred(), width()+direction*delta)
		}
		return true
	}
}

func (c *chats) resizePane(u *f.UI, sidebar bool, preferred *int, requested int) {
	var lo, hi, current int
	if sidebar {
		lo, hi, current = minSidebarWidth, c.sidebarWidthLimit(), c.sidebarWidth()
	} else {
		lo, hi, current = minInspectorWidth, c.inspectorWidthLimit(), c.inspectorWidth()
	}
	if next := min(max(lo, requested), hi); next != current {
		*preferred = next
		c.applyPaneResize(u)
	}
}

func (c *chats) applyPaneResize(u *f.UI) {
	c.viewportChanged = true
	defer func() { c.viewportChanged = false }()
	c.layoutDividers()
	c.reflow()
	if !c.resizePending {
		// Wake the host and request its regular layout pass even when the new
		// width still wraps to the same number of text columns.
		c.resizePending = u.Post(func() { c.resizePending = false })
	}
}
