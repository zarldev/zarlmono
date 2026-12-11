package whatsapp

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/types/events"
)

// RecoveryState describes whether a known linked connection needs recovery.
// Stopped is sticky until an explicit connection attempt calls Reset.
type RecoveryState struct {
	Pending bool
	Stopped bool
}

// Recovery serializes retries of a previously authenticated connection. Its zero
// value is dormant: only a Connected event enables recovery. It starts no workers;
// the foreground caller owns Retry, and must cancel and join it before shutdown.
type Recovery struct {
	mu                 sync.Mutex
	enabled, stopped   bool
	pending, running   bool
	generation, losses uint64
	delay              time.Duration
	next               time.Time
	cancel             context.CancelFunc
}

// Snapshot returns an independent snapshot of the recovery decision.
func (r *Recovery) Snapshot() RecoveryState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RecoveryState{Pending: r.pending && r.enabled && !r.stopped, Stopped: r.stopped}
}

// Observe records connection health without dialing or disconnecting in an event
// handler. Terminal failures inhibit later stale Connected/Disconnected events.
func (r *Recovery) Observe(event any) RecoveryState {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch event.(type) {
	case *events.LoggedOut, *events.ConnectFailure, *events.StreamError,
		*events.StreamReplaced, *events.ClientOutdated, *events.TemporaryBan:
		r.stop()
	case *events.Connected:
		if !r.stopped {
			r.enabled, r.pending = true, false
			r.delay, r.next = 0, time.Time{}
		}
	case *events.Disconnected, *events.KeepAliveTimeout:
		if r.enabled && !r.stopped {
			r.pending = true
			r.losses++
		}
	case *events.KeepAliveRestored:
		if !r.stopped && !r.running {
			r.pending = false
			r.delay, r.next = 0, time.Time{}
		}
	}
	return RecoveryState{Pending: r.pending && r.enabled && !r.stopped, Stopped: r.stopped}
}

func (r *Recovery) stop() {
	r.stopped, r.pending = true, false
	r.generation++
	if r.cancel != nil {
		r.cancel()
	}
}

// Stop pauses automatic recovery and cancels an active retry. The caller still
// owns the active Retry call and must wait for it to return.
func (r *Recovery) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stop()
}

// Reset permits a new explicit connection attempt, without enabling automatic
// dialing until authentication succeeds. It cancels any superseded retry.
func (r *Recovery) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stop()
	r.stopped, r.enabled = false, false
	r.delay, r.next = 0, time.Time{}
}

// Retry invokes connect only when a linked connection needs recovery and backoff
// has elapsed. Concurrent calls are no-ops while one attempt is running. Failures
// back off from one second to a thirty-second cap; cancellation pauses recovery.
// connect must honor its context and must never create a fresh pairing session.
func (r *Recovery) Retry(ctx context.Context, connect func(context.Context) error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	r.mu.Lock()
	if !r.enabled || r.stopped || !r.pending || r.running || time.Now().Before(r.next) {
		r.mu.Unlock()
		return false, nil
	}
	op, cancel := context.WithCancel(ctx)
	r.cancel, r.running = cancel, true
	generation, losses := r.generation, r.losses
	r.mu.Unlock()

	err := connect(op)
	if err == nil {
		err = op.Err()
	}
	r.mu.Lock()
	r.running, r.cancel = false, nil
	if r.generation == generation && !r.stopped {
		switch {
		case op.Err() != nil:
			r.stop()
		case err == nil && r.losses == losses:
			r.pending = false
			r.delay, r.next = 0, time.Time{}
		case err != nil || r.pending:
			r.pending = true
			if r.delay == 0 {
				r.delay = time.Second
			} else {
				r.delay = min(2*r.delay, 30*time.Second)
			}
			r.next = time.Now().Add(r.delay)
		}
	}
	r.mu.Unlock()
	cancel()
	return true, err
}

// RetryConnection recovers an existing authenticated connection after transient
// loss. It never opens a profile or starts QR pairing. Close cancels and joins it.
func (c *Client) RetryConnection(ctx context.Context) (bool, error) {
	if !c.begin() {
		return false, context.Canceled
	}
	defer c.wg.Done()
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client != nil && (!client.IsConnected() || !client.IsLoggedIn()) {
		c.recovery.Observe(&events.Disconnected{})
	}
	attempted, err := c.recovery.Retry(ctx, func(op context.Context) error {
		err := c.connect(op, true, true)
		if errors.Is(err, errNoSession) {
			c.recovery.Stop()
		}
		return err
	})
	state := c.recovery.Snapshot()
	if attempted && err != nil && !state.Stopped {
		c.SetConnection("Offline · reconnecting automatically", "", false, false)
	}
	return attempted, err
}

// PauseReconnect stops automatic recovery until the next explicit connection.
func (c *Client) PauseReconnect() {
	c.recovery.Stop()
}

func (c *Client) connectionFailure(status string) {
	if !c.recovery.Snapshot().Stopped {
		c.SetConnection(status, "", false, false)
	}
}
