package session

import (
	"context"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// CanQueue reports when the LiveRunner has been published to the window.
func (t *Thread) CanQueue() bool { return t.live != nil && t.active != nil && !t.active.stopping }

// Queue appends through the same steerer used by the terminal. Zero means the
// harness did not accept the input; the composer must retain its draft.
func (t *Thread) Queue(text string) int {
	if !t.CanQueue() {
		return 0
	}
	_, id := t.live.QueueAppend(text)
	return id
}

// Queued returns a snapshot, not a second queue owned by the desktop.
func (t *Thread) Queued() []engine.QueuedMessage {
	if t.live == nil {
		return nil
	}
	return t.live.QueueSnapshot()
}

// EditQueued changes an item only while it is still queued.
func (t *Thread) EditQueued(id int, text string) bool {
	return t.live != nil && t.live.QueueUpdate(id, text)
}

// RemoveQueued drops the exact item, not whichever item is now first.
func (t *Thread) RemoveQueued(id int) bool { return t.live != nil && t.live.QueueRemove(id) }

// Promote reserves the next unconsumed input after the previous turn drains.
// The harness removes it only when the new turn has finished preparation.
func (t *Thread) Promote(ctx context.Context, setup Launch) bool {
	if t.Busy() {
		return false
	}
	q := t.Queued()
	if len(q) == 0 || q[0].Message.Role != llm.RoleUser || strings.TrimSpace(q[0].Message.Content) == "" {
		return false
	}
	m := q[0]
	reservation, err := t.live.ReserveQueuedTurn(m.ID, m.Message.Content)
	if err != nil {
		return false
	}
	if !t.begin(ctx, setup, m.Message.Content, nil, reservation) {
		reservation.Release()
		return false
	}
	return true
}
