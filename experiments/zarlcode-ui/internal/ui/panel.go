package ui

import (
	"fmt"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

type detailKey struct {
	session, columns, id, revision int
	tab                            InspectorTab
	body, status, process          string
}
type panel struct {
	ui                           *f.UI
	wide                         bool
	processes, details, showJobs *f.Property[bool]
	newOutput                    *f.Property[bool]
	planLabel, jobs, activity    *f.Property[string]
	processList, view            *f.VirtualList
	rows                         []line
	process                      processView
	processControl               processControls
	processReaders               map[processReadKey]processReader
	showProcessLinks             *f.Property[bool]
	showProcessCall              *f.Property[bool]
	showProcessPreview           *f.Property[bool]
	launchingCall                int
	cache                        detailKey
}

func newPanel() panel {
	return panel{
		processes: f.NewProperty(false), details: f.NewProperty(true), showJobs: f.NewProperty(false), newOutput: f.NewProperty(false),
		planLabel: f.NewProperty("Plan"), jobs: f.NewProperty("Processes"), activity: f.NewProperty(""),
		processControl:   newProcessControls(),
		processReaders:   make(map[processReadKey]processReader),
		showProcessLinks: f.NewProperty(false), showProcessCall: f.NewProperty(false), showProcessPreview: f.NewProperty(false),
	}
}
func (c *chats) inspectorWidth() int {
	if c.inspector.narrow {
		return c.width
	}
	if c.width == 0 {
		return inspectorWidth
	}
	preferred := c.inspectorPreferred
	if preferred == 0 {
		preferred = int(inspectorWidth * c.zoom.factor)
	}
	if c.inspector.wide {
		if c.expandedPreferred != 0 {
			preferred = c.expandedPreferred
		} else {
			preferred = max(preferred, c.width*58/100)
		}
	}
	return min(max(preferred, minInspectorWidth), c.inspectorWidthLimit())
}

func (c *chats) inspectorWidthLimit() int {
	limit := c.width - minChatWidth - paneDividerWidth
	if c.sidebar.Get() && c.inspector.showChat.Get() {
		limit -= c.sidebarWidth()
		if c.sidebarDividerVisible() {
			limit -= paneDividerWidth
		}
	}
	return max(0, limit)
}

func (c *chats) expandInspector() {
	i := &c.inspector
	if i.narrow {
		return // The inspector already fills the viewport in narrow mode.
	}
	i.wide = !i.wide
	action, icon := "Expand inspector", lucide.Maximize2
	if i.wide {
		action, icon = "Restore inspector size", lucide.Minimize2
		if c.sidebar.Get() {
			c.showSidebar(false)
		}
	} else if !c.compact && !c.wideHidden {
		c.showSidebar(true)
	}
	if button, ok := i.ui.Lookup("expand-inspector"); ok {
		button.Icons.Leading = icon
		button.Text = action
		button.Accessibility.Label = &action
	}
	c.showInspector(true)
}
func (c *chats) detailView() f.Element {
	i := &c.inspector
	return f.NewVirtualList(f.VirtualListOptions{RowHeight: rowHeightDetail, FontFamily: f.MonospaceFont, OnActivate: c.activateDetail,
		AccessibleLabel: func(index int) string { return i.rows[index].text },
		Paint: func(r *f.Renderer, index int, b f.Rect, s f.VirtualRowState) {
			row := i.rows[index]
			size, weight := row.textStyle(true)
			if row.heading || row.code || s.Hovered {
				r.Fill(b, 0, graphite)
			}
			row.paintPatch(r, b)
			if s.Focused && row.detailAction() {
				r.Fill(f.Rect{X: b.X, Y: b.Y, W: 2, H: b.H}, 0, focus)
			}
			gutter := row.patch.inset(r.TextScale())
			b.X += detailTextInset + gutter
			b.W -= 2*detailTextInset + gutter
			if i.tool.Get() && b.W <= 0 {
				return
			}
			textBox := b
			if row.copyText != "" && i.tool.Get() {
				width := min(b.W/3, 48*r.TextScale())
				copyBox := f.Rect{X: b.X + b.W - width, Y: b.Y, W: width, H: b.H}
				textBox.W -= width + spaceXS
				label, _ := fitToolText("copy", width, rendererTextWidth(r, toolMetaSize, toolMetaWeight))
				r.Clip(copyBox, 0, func() { r.Text(copyBox, label, toolMetaSize, toolMetaWeight, steel, false) })
			}
			paint := func() {
				c.mark.paint(r, "inspect-body", index, row, textBox, size, weight)
				if len(row.spans) > 0 {
					paintSpans(r, textBox, row.spans)
				} else {
					r.Text(textBox, row.text, size, weight, row.tint, false)
				}
			}
			if !i.tool.Get() {
				if row.copyText != "" && len(row.spans) == 0 {
					r.Text(f.Rect{X: b.X + b.W - 48, Y: b.Y, W: 48, H: b.H}, "copy", 12, 600, steel, false)
				}
				paint()
			} else if textBox.W > 0 {
				r.Clip(textBox, 0, paint)
			}
		},
	}).ID("inspect-body").Into(&i.view).Grow(1).Basis(f.Px(0)).OnScroll(c.processScrolled)
}

func countedTab(name string, count int) string {
	if count == 0 {
		return name
	}
	return fmt.Sprintf("%s %d", name, count)
}

// A status-only result adds nothing below the call header. This is a
// presentation rule, not exit evidence: Inspect still shows the original.
func inlineOutput(call session.Call) string {
	if call.Failure != "" {
		return call.Failure
	}
	text := strings.TrimSpace(call.Output)
	if text == callStatus(call) || text == "done" && call.Done {
		return ""
	}
	if call.Kind == session.ActivityShell && (text == "[exit 0]" || call.Exit != "" && text == "["+call.Exit+"]") {
		return ""
	}
	return text
}

func outputSummary(call session.Call) string {
	text := inlineOutput(call)
	if v, ok := decodeValue(text); ok {
		switch x := v.(type) {
		case []any:
			return fmt.Sprintf("%d results", len(x))
		case map[string]any:
			return fmt.Sprintf("%d fields", len(x))
		}
	}
	// Start at the first line of actual output, not the shell's exit footer.
	first, _, _ := strings.Cut(text, "\n")
	return first
}
