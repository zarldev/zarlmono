// Package attention delivers a content-free, user-enabled desktop signal.
package attention

import (
	"context"
	"os/exec"
	"time"
)

// Desktop sends a generic notice without passing any workspace or model data
// across the desktop notification boundary. Never resolve tools from PATH.
func Desktop(ctx context.Context) error {
	return exec.CommandContext(ctx, "/usr/bin/notify-send", "--app-name=Zarlcode", "--expire-time=8000", "--hint=boolean:transient:true",
		"Zarlcode · Attention needed", "Check background work in Sessions → Needs attention.").Run()
}

// Delivery is owned by one window and called only on its view thread. Multiple
// simultaneous failures share one notice. A dropped duplicate is still listed
// in Sessions; there is no retry loop or permanent background goroutine.
type Delivery struct {
	cancel context.CancelFunc
	result <-chan error
	next   time.Time
}

// Send starts at most one bounded notification process per burst.
func (d *Delivery) Send(now time.Time, notify func(context.Context) error) {
	if d.Pending() || now.Before(d.next) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	result := make(chan error, 1)
	d.cancel, d.result, d.next = cancel, result, now.Add(5*time.Second)
	go func() {
		defer cancel()
		result <- notify(ctx)
	}()
}

// Pending reports whether the view needs another update to collect delivery.
func (d *Delivery) Pending() bool { return d.result != nil }

// Poll consumes a finished delivery without blocking the window.
func (d *Delivery) Poll() error {
	select {
	case err := <-d.result:
		d.result, d.cancel = nil, nil
		return err
	default:
		return nil
	}
}

// Close cancels and drains an outstanding delivery before disable or teardown.
func (d *Delivery) Close() {
	if d.Pending() {
		d.cancel()
		<-d.result
	}
	*d = Delivery{}
}
