package ui

import (
	"fmt"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

// These folds are per session and independent of real execution batches.
type activityDisplay struct {
	view ToolView
	open map[int]bool
}

func (view ToolView) label() string {
	switch view {
	case ToolViews.BYTOOL:
		return "By tool"
	case ToolViews.SUMMARYVIEW:
		return "Summary"
	default:
		return "In order"
	}
}

func (c *chats) setToolView(view ToolView) {
	s := &c.items[c.current]
	if s.display.view == view {
		return
	}
	s.display = activityDisplay{view: view, open: make(map[int]bool)}
	c.mark.clear()
	c.committed = -1
	c.refresh(false)
}

func (c *chats) toolDisplayControl() f.Element {
	const hint = "Tool calls per message: In order → By tool → Summary"
	c.toolViewLabel = f.NewProperty(c.items[c.current].display.view.label())
	label := f.Computed(c.toolViewLabel, func(view string) string { return "Tool calls: " + view })
	return f.Button(label.Get()).ID("tool-view").BindText(label).Variant(f.Outline).FontSize(metaSize).
		Height(f.TextPx(24)).Basis(f.TextPx(132)).MinWidth(f.Px(0)).TextAlign(f.TextAlignStart).
		WithTooltip(hint).WithTooltipOptions(f.TooltipOptions{MaxWidth: 300}).OnClick(c.cycleToolView)
}

func (c *chats) cycleToolView() {
	switch c.items[c.current].display.view {
	case ToolViews.ORDERED:
		c.setToolView(ToolViews.BYTOOL)
	case ToolViews.BYTOOL:
		c.setToolView(ToolViews.SUMMARYVIEW)
	default:
		c.setToolView(ToolViews.ORDERED)
	}
}

func (c *chats) addToolViews() {
	for _, view := range []ToolView{ToolViews.ORDERED, ToolViews.BYTOOL, ToolViews.SUMMARYVIEW} {
		item := command.Descriptor{ID: command.ID("activity." + view.String()), Title: "Tool calls: " + view.label(), Slash: "/" + view.String()}
		c.actions = append(c.actions, workbenchAction{item, func(c *chats, _ *f.UI) { c.setToolView(view) }})
	}
}

// Render only one contiguous run of visible activity. Never reorder the
// session's history, or use presentation groups to change inspector ancestry.
func (c *chats) renderBlock(ids []int) {
	if len(ids) == 0 {
		return
	}
	s := &c.items[c.current]
	if s.display.view == ToolViews.SUMMARYVIEW {
		c.renderFold("", ids)
		return
	}
	buckets := make(map[string][]int)
	var names []string
	for _, id := range ids {
		name := s.thread.Tool(id).Name
		if len(buckets[name]) == 0 {
			names = append(names, name)
		}
		buckets[name] = append(buckets[name], id)
	}
	for _, name := range names {
		c.renderFold(name, buckets[name])
	}
}

func (c *chats) renderFold(name string, ids []int) {
	s := &c.items[c.current]
	t := &s.thread
	key := ids[0]
	if len(ids) > 1 {
		failed, running, changes := 0, 0, 0
		for _, id := range ids {
			call := t.Tool(id)
			switch {
			case callFailed(call):
				failed++
			case !call.Done:
				running++
			}
			if call.ChangeMessage != 0 {
				changes++
			}
		}
		title := fmt.Sprintf("%d calls", len(ids))
		if name != "" {
			title = fmt.Sprintf("%s × %d", friendlyName(name), len(ids))
		}
		mark := "▸ "
		if s.display.open[key] {
			mark = "▾ "
		}
		parts := []string{mark + title}
		color := steel
		if failed > 0 {
			parts = append(parts, fmt.Sprintf("%d failed", failed))
			color = salmon
		}
		if running > 0 {
			parts = append(parts, fmt.Sprintf("%d running", running))
			if failed == 0 {
				color = amber
			}
		}
		if failed+running == 0 {
			parts = append(parts, "done")
		}
		if changes > 0 {
			parts = append(parts, fmt.Sprintf("%d diff%s", changes, plural(changes)))
		}
		c.lines = append(c.lines, line{text: strings.Join(parts, " · "), fold: key, heading: true, code: true, tint: color})
		if !s.display.open[key] {
			return
		}
	}
	for _, id := range ids {
		row := line{call: id, code: true}
		if len(ids) > 1 {
			row.group = key
		}
		c.lines = append(c.lines, row)
		c.addCallDetails(id, row.group != 0)
	}
}

// Standalone operations already disclose their outcomes; grouped edits also
// have their own disclosure inside the enclosing activity group.
func disclosesCall(call session.Call, grouped bool) bool {
	return !grouped || call.Kind == session.ActivityImage || call.Kind == session.ActivityEdit || call.ChangeMessage != 0
}

func (c *chats) addCallDetails(id int, grouped bool) {
	s := &c.items[c.current]
	call := s.thread.Tool(id)
	if !disclosesCall(call, grouped) || !s.expanded[id] {
		return
	}
	if call.Kind == session.ActivityImage && call.Done && call.Failure == "" {
		c.addImage(id, call.ImagePath)
	} else {
		c.lines = append(c.lines, line{call: id, section: "outcome", code: true})
	}
	if call.ChangeMessage != 0 {
		c.addDiff(call.ChangeMessage)
	}
}

const viewDiffLabel = "View diff"

func (c *chats) addDiff(message int) {
	change := c.items[c.current].thread.ChangeAt(message)
	row := line{text: change.Path, path: change.Path, diffMessage: message + 1, tint: muted, code: true}
	row.diffStats(change.Diff)
	c.lines = append(c.lines, row)
}

func (c *chats) toggleFold(id int) {
	s := &c.items[c.current]
	s.display.open[id] = !s.display.open[id]
	c.committed = -1
	c.refresh(false)
}

func showOperation(call session.Call, group ActivityRow, id int) bool {
	return !(call.Kind == session.ActivityBatch && group.Header && group.Group == id && call.Done && !callFailed(call))
}
