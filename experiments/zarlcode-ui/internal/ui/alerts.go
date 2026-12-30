package ui

import (
	"os"
	"runtime"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/attention"
)

type backgroundAlerts struct {
	delivery attention.Delivery
	enabled  bool
}

func (c *chats) alertSwitch(u *f.UI) f.Element {
	button := iconAction("attention-alerts", "Desktop alerts off · Notify when a background session needs attention", lucide.BellOff, func() {
		c.toggleAlerts(u)
	})
	button.Widget.Hidden = runtime.GOOS != "linux"
	return button
}

func (c *chats) toggleAlerts(u *f.UI) {
	if runtime.GOOS != "linux" {
		c.alertMessage(u, "Desktop alerts are available on Linux")
		return
	}
	on := !c.alerts.enabled
	if on {
		if file, err := os.Stat("/usr/bin/notify-send"); err != nil || !file.Mode().IsRegular() || file.Mode()&0111 == 0 {
			c.alertMessage(u, "Desktop alerts unavailable · notify-send not installed")
			return
		}
	}
	c.alerts.enabled = on
	button, _ := u.Lookup("attention-alerts")
	button.Icons.Leading = lucide.BellOff
	button.Variant = f.Ghost
	button.Tooltip = "Desktop alerts off · Notify when a background session needs attention"
	if on {
		button.Icons.Leading = lucide.Bell
		button.Variant = f.Secondary
		button.Tooltip = "Desktop alerts on for this window · Disable notifications"
	} else {
		c.alerts.delivery.Close()
	}
	button.Accessibility.Label = &button.Tooltip
	c.alertMessage(u, button.Tooltip)
}

func (c *chats) alertMessage(u *f.UI, message string) {
	if c.startPage.shown.Get() {
		c.startPage.notice.Set(message)
	} else {
		c.status.Set(message)
	}
	u.Announce(message)
}

// Compare transitions rather than rescanning recorded failures. Visiting an
// existing problem, changing filters or enabling alerts never emits a notice.
func (c *chats) alertIfNew(slot int, previous bool, now time.Time) {
	if !c.alerts.enabled || previous || slot == c.current || c.shutdownPending() {
		return
	}
	if c.items[slot].needsAttention() {
		c.alerts.delivery.Send(now, attention.Desktop)
	}
}

func (c *chats) pollAlerts() bool {
	if err := c.alerts.delivery.Poll(); err != nil {
		u := c.inspector.ui
		c.toggleAlerts(u)
		c.alertMessage(u, "Desktop alerts unavailable · disabled for this window")
		return true
	}
	return false
}
