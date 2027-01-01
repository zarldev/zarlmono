package ui

import (
	"encoding/json"
	"fmt"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// A filter changes the read-only projection, never the harness plan or mode.
type planFilter string

const (
	planFocus      planFilter = "" // The zero value shows active and remaining steps.
	planAllSteps   planFilter = "all"
	planMarkdown   planFilter = "markdown"
	planOperations planFilter = "operations"
)

var planFilters = [...]struct {
	filter           planFilter
	id, label, title string
}{
	{planFocus, "plan-focus", "Focus", "Active and remaining steps"},
	{planAllSteps, "plan-all", "All steps", "All steps"},
	{planMarkdown, "plan-markdown", "Markdown", "Saved plan Markdown"},
	{planOperations, "plan-operations", "Operations", "Plan operation log"},
}

func (c *chats) planControls() f.Element {
	i := &c.inspector
	buttons := make([]f.Element, 0, len(planFilters))
	for _, option := range planFilters {
		buttons = append(buttons, f.Button(option.label).ID(option.id).AccessibleName(option.title).
			Small().FontSize(12).Padding(4, 5).Variant(f.Ghost).MinWidth(f.Px(0)).
			OnClick(func() {
				s := &c.items[c.current]
				s.planFilter = option.filter
				c.syncInspector()
			}))
	}
	return f.FlexColumn(
		label("", steel).ID("plan-progress").BindText(i.planProgress).BindVisible(i.hasPlanSteps).NoShrink(),
		f.FlexRow(buttons...).Align(f.AlignCenter).Gap(3).NoShrink(),
	).BindVisible(i.showPlan).Gap(4).NoShrink()
}

func (c *chats) syncPlanControls(t *session.Thread, filter planFilter, visible bool) {
	i := &c.inspector
	i.showPlan.Set(visible)
	if !visible {
		return
	}
	for _, option := range planFilters {
		button, _ := i.ui.Lookup(option.id)
		button.Variant = f.Ghost
		if option.filter == filter {
			button.Variant = f.Secondary
		}
	}
	done, total := t.PlanProgress()
	i.hasPlanSteps.Set(total > 0)
	if total > 0 {
		active := t.ActivePlanSteps()
		i.planProgress.Set(fmt.Sprintf("%d/%d complete · %d active · %d remaining", done, total, active, total-done-active))
	}
}

func (d *detailRows) planStep(step code.PlanStep) {
	marker, tint := "○ Pending · ", muted
	switch step.Status {
	case code.StepStatuses.COMPLETED:
		marker, tint = "✓ Completed · ", sage
	case code.StepStatuses.INPROGRESS:
		marker, tint = "● Active · ", amber
	}
	start := len(d.rows)
	columns := d.columns
	d.columns = max(12, columns-len([]rune(marker)))
	d.markdown(step.Text)
	d.columns = columns
	if start == len(d.rows) {
		d.add(marker+step.Text, tint, false)
		return
	}
	row := &d.rows[start]
	row.text = marker + row.text
	row.spans = append([]span{{text: marker, runStyle: runStyle{color: tint, size: 14, weight: 650}}}, row.spans...)
}

func (d *detailRows) planLog(t *session.Thread, ids []int) {
	if len(ids) == 0 {
		d.add("No plan operations recorded for this session.", muted, false)
		return
	}
	d.add("Select an operation to open its details.", muted, false)
	for _, id := range ids {
		call := t.Tool(id)
		visual := visualStatus(callState(call))
		start := len(d.rows)
		d.add(fmt.Sprintf("%s  %s · %s · #%d", visual.Glyph, friendlyName(call.Name), callStatus(call), id), visual.Color, true)
		for i := start; i < len(d.rows); i++ {
			d.rows[i].call = id
		}
		if call.Failure != "" {
			d.add(call.Failure, salmon, false)
		}
	}
}

// Saved Markdown is previewed from successful recorded operations, not read
// from disk. In particular an append may not have a recorded base document.
func (d *detailRows) savedPlans(t *session.Thread, ids []int) {
	found := false
	for _, id := range ids {
		call := t.Tool(id)
		if !call.Done || callFailed(call) {
			continue
		}
		appendOnly := call.Name == string(code.ToolNameSavePlanAppend)
		if !appendOnly && call.Name != string(code.ToolNameSavePlan) {
			continue
		}
		if !found {
			d.add("Recorded Markdown · open a document heading for its operation.", muted, false)
			found = true
		}
		var input struct{ Name, Content string }
		parsed := json.Unmarshal([]byte(call.Input), &input) == nil
		name := strings.TrimSpace(input.Name)
		if name == "" {
			name = "Saved plan"
		} else {
			name += ".md"
		}
		if appendOnly {
			name += " · appended excerpt"
		}
		start := len(d.rows)
		d.title(name)
		for i := start; i < len(d.rows); i++ {
			d.rows[i].call = id
		}
		if parsed && input.Content != "" {
			d.markdown(input.Content)
		} else {
			d.add("Markdown not retained for this operation.", muted, false)
			d.payload(call.Output)
		}
	}
	if !found {
		d.add("No Markdown documents saved in this session.", muted, false)
		d.plain("Check Operations for attempted saves, or ask the agent to save the plan.")
	}
}
