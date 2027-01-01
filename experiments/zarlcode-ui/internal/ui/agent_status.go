package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

type composerActivity struct {
	workingTime, planCount, delegationText *f.Property[string]
	hasPlan, hasDelegation                 *f.Property[bool]
	delegation                             platformruntime.Delegation
	delegationNext                         time.Time
	actionNext                             time.Time
	actionShown, actionPending             string
}

// The status row follows the active turn, not the inspector's pinned selection.
func (c *chats) agentStatusRow() f.Element {
	c.workingTime = f.NewProperty("")
	c.hasPlan = f.NewProperty(false)
	c.planCount = f.NewProperty("")
	c.delegationText = f.NewProperty("")
	c.hasDelegation = f.NewProperty(false)
	progress := f.Computed2(c.hasPlan, c.hasDelegation, func(plan, agents bool) bool { return plan || agents })
	visible := f.Computed2(c.status, progress, func(state string, progress bool) bool {
		return progress || state != "ready"
	})
	return f.FlexRow(
		f.NewSpinner().ID("agent-spinner").AccessibleName("Agent working").Size(16, 16).Color(amber).BindVisible(c.canStop).NoShrink(),
		f.FlexRow(
			chromeText("", ink).ID("state").BindText(c.status).MinWidth(f.Px(0)),
			label("", muted).ID("working-time").BindText(c.workingTime).BindVisible(c.canStop).FontSize(metaSize).NoShrink(),
		).Align(f.AlignCenter).Gap(spaceSM).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0)),
		f.Button("Sub-agents").ID("sub-agent-status").Small().Padding(2, spaceXS).FontSize(metaSize).Variant(f.Ghost).
			BindVisible(c.hasDelegation).BindText(c.delegationText).WithTooltip("Open Agents for this turn").
			OnClick(func() {
				c.items[c.current].agentID = c.delegation.Focus.ID
				c.inspectTab(InspectorTabs.AGENTS)
				c.focusRun(c.delegation.Focus.ID)
			}).MinWidth(f.Px(48)),
		f.Button("Plan").ID("step-count").Small().Padding(2, spaceXS).FontSize(metaSize).Variant(f.Ghost).
			BindVisible(c.hasPlan).BindText(c.planCount).WithTooltip("Completed plan steps · open plan").
			OnClick(func() { c.inspectTab(InspectorTabs.PLAN) }).NoShrink(),
		iconAction("working-details", "Inspect current run", lucide.Activity, func() {
			c.items[c.current].agentID = ""
			c.inspectTab(InspectorTabs.AGENTS)
		}).BindVisible(c.canStop),
	).ID("agent-status").BindVisible(visible).Align(f.AlignCenter).Gap(spaceXS).Height(f.TextPx(rowHeightCompact)).NoShrink()
}

func (c *chats) syncProgress() {
	t := &c.items[c.current].thread
	done, total := t.PlanProgress()
	c.hasPlan.Set(total > 0)
	if total > 0 {
		next := fmt.Sprintf("Plan %d/%d", done, total)
		if done > 0 && next != c.planCount.Get() && t.Busy() {
			c.cues.plan = c.startCue()
		}
		c.planCount.Set(next)
	}
	c.delegation = t.Delegation()
	if !t.Busy() {
		// A settled turn has no live work to time, even if a child could not
		// publish a terminal callback during shutdown.
		c.delegation.Stopped += c.delegation.Active + c.delegation.Starting
		c.delegation.Active, c.delegation.Starting = 0, 0
	}
	c.renderDelegation(time.Now())
	c.tickWorkingTime()
}

// Coalesce bursts of routine tool labels only. The first action, stops,
// errors and other non-running states are always shown immediately.
const actionInterval = 100 * time.Millisecond

func (c *chats) clearAction() {
	c.actionNext = time.Time{}
	c.actionShown, c.actionPending = "", ""
}

func (c *chats) showAction(text string, running bool) {
	if !running {
		c.clearAction()
		c.status.Set(text)
		return
	}
	now := time.Now()
	if now.Before(c.actionNext) && c.actionShown == c.status.Get() {
		c.actionPending = text
		return
	}
	c.actionPending = ""
	if text != c.actionShown || text != c.status.Get() {
		c.status.Set(text)
		c.actionShown, c.actionNext = text, now.Add(actionInterval)
	}
}

// The normal frame pump drives the native spinner. Update clock labels each
// second without reprojecting or scrolling the conversation.
func (c *chats) tickWorkingTime() bool {
	if !c.items[c.current].thread.Busy() {
		return false
	}
	now := time.Now()
	actionChanged := false
	if c.actionPending != "" && !now.Before(c.actionNext) {
		// Never overwrite an intervening notice from another control.
		if c.status.Get() == c.actionShown && c.actionPending != c.actionShown {
			c.showAction(c.actionPending, true)
			actionChanged = true
		}
		c.actionPending = ""
	}
	delegationChanged := !c.delegationNext.IsZero() && !now.Before(c.delegationNext) && c.renderDelegation(now)
	elapsed := now.Sub(c.items[c.current].thread.RunningSince()).Truncate(time.Second)
	text := elapsed.String()
	if text == c.workingTime.Get() {
		return delegationChanged || actionChanged
	}
	c.workingTime.Set(text)
	return true
}

func (c *chats) renderDelegation(now time.Time) bool {
	d := c.delegation
	c.delegationNext = time.Time{}
	var parts []string
	switch {
	case d.Active == 1:
		if d.Focus.Name == "" {
			parts = append(parts, "1 sub-agent active")
		} else {
			parts = append(parts, "1 sub-agent: "+ansi.Truncate(strings.Join(strings.Fields(d.Focus.Name), " "), 18, "…"))
		}
		elapsed := d.Focus.Elapsed(now)
		parts = append(parts, elapsed.Truncate(time.Second).String())
		c.delegationNext = now.Add(time.Second - elapsed%time.Second)
	case d.Active > 1:
		parts = append(parts, fmt.Sprintf("%d sub-agents active", d.Active))
	}
	if d.Starting > 0 {
		if d.Active == 0 {
			parts = append(parts, "Starting "+subAgentCount(d.Starting)+"…")
		} else {
			parts = append(parts, fmt.Sprintf("%d starting", d.Starting))
		}
	}
	if total := d.Completed + d.Failed + d.Stopped; total != 0 && len(parts) == 0 {
		parts = append(parts, subAgentCount(total))
	}
	if d.Completed > 0 && d.Active+d.Starting == 0 {
		if d.Failed+d.Stopped == 0 {
			parts[0] += " done"
		} else {
			parts = append(parts, fmt.Sprintf("%d done", d.Completed))
		}
	}
	if d.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", d.Failed))
	}
	if d.Stopped > 0 {
		parts = append(parts, fmt.Sprintf("%d stopped", d.Stopped))
	}
	text := strings.Join(parts, " · ")
	if text != "" {
		button, _ := c.inspector.ui.Lookup("sub-agent-status")
		button.Tooltip = text + " · Open Agents for this turn"
		if c.columns < 42 {
			switch {
			case d.Failed > 0:
				text = fmt.Sprintf("%d failed", d.Failed)
			case d.Active+d.Starting > 0:
				text = subAgentCount(d.Active + d.Starting)
			default:
				text = subAgentCount(d.Completed + d.Stopped)
			}
		}
	}
	if text == c.delegationText.Get() {
		return false
	}
	c.delegationText.Set(text)
	c.hasDelegation.Set(text != "")
	return true
}

func subAgentCount(count int) string {
	if count == 1 {
		return "1 sub-agent"
	}
	return fmt.Sprintf("%d sub-agents", count)
}

func workingAction(call session.Call, count, columns int) string {
	var action string
	switch {
	case call.IsPlan():
		action = "Updating plan"
	case call.IsControl():
		action = friendlyName(call.Name)
	case call.Kind == session.ActivityShell:
		action = "Running shell command"
	case call.Kind == session.ActivityBatch:
		action = "Running tools"
	case call.Kind == session.ActivityRead || call.Kind == session.ActivityEdit || call.Kind == session.ActivityList || call.Kind == session.ActivitySearch:
		action = strings.Join(strings.Fields(ansi.Strip(summary(call))), " ")
	default:
		action = "Running " + friendlyName(call.Name)
	}
	if count > 1 {
		action += fmt.Sprintf(" · %d active calls", count)
	}
	return ansi.Truncate(action, max(15, columns-5), "…")
}
