package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"
)

type retryResult struct {
	generation uint64
	attempted  bool
	err        error
}

// retryConnection uses the existing foreground tick instead of a background
// reconnect loop. The backend owns backoff and joins active work on Close.
func (m *Model) retryConnection() tea.Cmd {
	source, ok := m.backend.(interface {
		RetryConnection(context.Context) (bool, error)
	})
	if !ok || m.options.Demo || m.quitting || m.ctx.Err() != nil || m.state.Connected || m.state.Busy || m.overlay != "" || m.cancelConnection != nil || m.cancelRetry != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelRetry = cancel
	m.retryGeneration++
	generation := m.retryGeneration
	return func() tea.Msg {
		attempted, err := source.RetryConnection(ctx)
		return retryResult{generation: generation, attempted: attempted, err: err}
	}
}

func (m *Model) stopRetry() {
	m.retryGeneration++
	if m.cancelRetry != nil {
		m.cancelRetry()
		m.cancelRetry = nil
	}
}

func (m *Model) pauseReconnect() {
	if source, ok := m.backend.(interface{ PauseReconnect() }); ok {
		source.PauseReconnect()
	}
	m.stopRetry()
}

func (m *Model) acceptRetry(msg retryResult) {
	if msg.generation != m.retryGeneration {
		return
	}
	m.stopRetry()
	m.refresh()
	if msg.attempted && msg.err == nil && m.state.Connected {
		m.status, m.statusError = "", false
	}
}
