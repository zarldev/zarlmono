package whatsapp

import "github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"

// Snapshot reconciles the visible connection state with the live socket, since
// the upstream client does not emit Disconnected for every local socket close.
func (c *Client) Snapshot() chat.State {
	state := c.Book.Snapshot()
	c.mu.Lock()
	client, closed := c.client, c.closed
	state.MediaVersion = c.mediaVersion
	c.mu.Unlock()
	if state.Connected && (closed || client == nil || !client.IsConnected() || !client.IsLoggedIn()) {
		state.Connected = false
		state.Busy = false
		state.Status = "Disconnected · c to reconnect"
	}
	if c.recovery.Snapshot().Pending && !state.Connected && !state.Busy {
		state.Status = "Offline · reconnecting automatically"
	}
	return state
}
