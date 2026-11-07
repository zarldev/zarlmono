package libraryauth

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"
)

// requestGate belongs to one Client. A slot spans the response body lifetime, so
// completion (rather than dispatch) determines the next request's pacing.
type requestGate struct {
	slot         chan struct{}
	ctx          context.Context
	mu           sync.Mutex
	minInterval  time.Duration
	nextAllowed  time.Time
	blockedUntil time.Time
	blocked      *HTTPError
}

// newRequestGate returns cancellation to its Client owner; Close calls it once.
func newRequestGate() (*requestGate, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	g := &requestGate{slot: make(chan struct{}, 1), ctx: ctx, minInterval: time.Second}
	g.slot <- struct{}{}
	var once sync.Once
	return g, func() { once.Do(func() { cancel() }) }
}

func (g *requestGate) acquire(ctx context.Context, operation string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.ctx.Done():
		return context.Canceled
	case <-g.slot:
	}
	for {
		if err := ctx.Err(); err != nil {
			g.releaseSlot()
			return err
		}
		if g.ctx.Err() != nil {
			g.releaseSlot()
			return context.Canceled
		}
		g.mu.Lock()
		blocked, next := g.blocked, g.nextAllowed
		until := g.blockedUntil
		g.mu.Unlock()
		if blocked != nil && time.Now().Before(until) {
			g.releaseSlot()
			blockedStatus := *blocked
			blockedStatus.FromCooldown = true
			blockedStatus.Operation = operation
			blockedStatus.RetryAfter = time.Until(until)
			blockedStatus.RetryAt = until
			return &blockedStatus
		}
		if delay := time.Until(next); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				g.releaseSlot()
				return ctx.Err()
			case <-g.ctx.Done():
				timer.Stop()
				g.releaseSlot()
				return context.Canceled
			}
			continue
		}
		return nil
	}
}

func (g *requestGate) releaseSlot() { g.slot <- struct{}{} }

func (g *requestGate) complete() {
	g.mu.Lock()
	g.nextAllowed = time.Now().Add(g.minInterval)
	g.mu.Unlock()
	g.releaseSlot()
}

func (g *requestGate) observe(resp *http.Response) *HTTPError {
	h := httpStatus(resp)
	if resp.StatusCode != http.StatusTooManyRequests {
		return h
	}
	until := h.RetryAt
	if !h.RetryAfterPresent || !until.After(time.Now()) {
		until = time.Now().Add(time.Minute)
	}
	g.mu.Lock()
	if until.After(g.blockedUntil) {
		g.blockedUntil = until
		blockedStatus := *h
		g.blocked = &blockedStatus
	}
	g.mu.Unlock()
	return h
}

type gateBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
	status  *HTTPError
}

func (b *gateBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}
