package ui

import (
	"fmt"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

// Total token flow and the current context are different quantities. Only
// the sampled root history can be compared with this model's context window.
type usageDisplay struct {
	open, visible, hasNotice             *f.Property[bool]
	label, target, flow, context, notice *f.Property[string]
	cost                                 *f.Property[string]
}

func (c *chats) usageButton() f.Element {
	d := &c.usage
	d.visible, d.label = f.NewProperty(false), f.NewProperty("")
	return f.Button("Usage").ID("session-usage").Variant(f.Ghost).Small().Padding(spaceXS, spaceXS).
		FontSize(metaSize).MinWidth(f.Px(0)).BindText(d.label).BindVisible(d.visible).
		WithTooltip("Session tokens and context · /usage").OnClick(func() { c.openUsage(c.inspector.ui) })
}

func (c *chats) usageDialog() f.Element {
	d := &c.usage
	d.open, d.hasNotice = f.NewProperty(false), f.NewProperty(false)
	d.target, d.flow, d.context, d.notice = f.NewProperty(""), f.NewProperty(""), f.NewProperty(""), f.NewProperty("")
	d.cost = f.NewProperty("")
	return f.Dialog(
		chromeText("", muted).ID("usage-target").BindText(d.target),
		f.Text("").ID("usage-notice").BindText(d.notice).BindVisible(d.hasNotice).Color(amber),
		rule(),
		chromeText("Session tokens", ink).Weight(headingWeight),
		f.Text("").ID("usage-tokens").BindText(d.flow).FontSize(controlSize),
		f.Text("").ID("usage-cost").BindText(d.cost).FontSize(controlSize).Color(muted),
		chromeText("Estimated root context", ink).Weight(headingWeight),
		f.Text("").ID("usage-context").BindText(d.context).FontSize(controlSize),
		f.FlexRow(space(), f.Button("Close").ID("usage-close").CloseTarget("usage-dialog")),
	).ID("usage-dialog").Title("Usage and context").BindOpen(d.open)
}

func (c *chats) openUsage(u *f.UI) {
	c.syncUsage()
	c.usage.open.Set(true)
	u.Post(func() { u.FocusWidget("usage-close") })
}

func compactTokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprint(n)
	}
}

func contextLabel(usage session.Usage) (string, string) {
	if usage.Window <= 0 {
		return "", "Context window not reported."
	}
	if !usage.ContextKnown {
		return "", fmt.Sprintf("%d token window · usage not yet available", usage.Window)
	}
	left := max(0, usage.Window-usage.ContextUsed)
	percent := int(100 * float64(left) / float64(usage.Window))
	prefix, note := "", ""
	if usage.Estimated {
		prefix = "~"
		note = "\nEstimated at 4 bytes per token from the last sampled history. Reserves and request overhead are excluded."
	}
	return fmt.Sprintf("%s%d%% left", prefix, percent),
		fmt.Sprintf("%s%d of %d tokens used · %s%d remaining%s", prefix, usage.ContextUsed, usage.Window, prefix, left, note)
}

func costLabel(t *session.Thread, cost session.Cost) string {
	if !cost.Reported {
		return "Cost not reported with a currency"
	}
	label := "Provider-reported cost"
	if cost.Partial {
		label = "Partial reported cost"
	}
	if !cost.Mixed {
		return fmt.Sprintf("%s · %.8g %s", label, cost.Amount, cost.Currency)
	}
	var amounts []string
	for _, part := range t.Costs() {
		amounts = append(amounts, fmt.Sprintf("%.8g %s", part.Amount, part.Currency))
	}
	return label + " · " + strings.Join(amounts, " · ")
}

func (c *chats) syncUsage() {
	t := &c.items[c.current].thread
	usage := t.Usage()
	d := &c.usage
	cost := t.Cost()
	d.cost.Set(costLabel(t, cost))
	context, detail := contextLabel(usage)
	d.context.Set(detail)
	d.target.Set(t.ModelLabel("No active model"))
	d.notice.Set(usage.Notice)
	d.hasNotice.Set(usage.Notice != "")
	label := context
	if label == "" && cost.Reported {
		label = "Usage"
	}
	flow := "Usage not reported."
	if usage.Reported {
		label = compactTokens(usage.Total) + " tokens"
		if usage.Partial {
			label += "*"
		}
		if context != "" {
			label += " · " + context
		}
		flow = fmt.Sprintf("%d reported · %d input · %d output", usage.Total, usage.Input, usage.Output)
		if usage.Cached > 0 {
			flow += fmt.Sprintf("\n%d cached (included in input)", usage.Cached)
		}
	}
	switch {
	case usage.HistoryMissing:
		flow += "\nEarlier session usage was not saved."
	case usage.Partial:
		flow += "\nPartial total · not all usage is available."
	}
	if usage.Notice != "" {
		signal := "Provider update"
		lower := strings.ToLower(usage.Notice)
		switch {
		case strings.Contains(lower, "quota"):
			signal = "Quota exhausted"
		case strings.Contains(lower, "rate limit"):
			signal = "Rate limit"
		case strings.Contains(lower, "retry"):
			signal = "Retry"
		case strings.Contains(lower, "compact"):
			signal = "Compaction"
		}
		if label != "" {
			signal += " · " + label
		}
		label = signal
	}
	d.flow.Set(flow)
	d.visible.Set(label != "")
	d.label.Set(label)
	button, _ := c.inspector.ui.Lookup("session-usage")
	button.Tooltip = "Session tokens and context · /usage"
	if usage.Notice != "" {
		button.Tooltip = usage.Notice + " · /usage"
	}
}
