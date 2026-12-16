package tui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
)

type discoveryReloadedMsg struct {
	op        *inspectionOperation
	sessionID string
	report    engine.DiscoveryReport
	err       error
}

// Reload borrows the inspector's single worker slot. Foreground input can
// cancel and drain it, and shutdown joins even an unacknowledged command.
func (m *UI) reloadDiscovery() tea.Cmd {
	if m.live == nil || m.inspectionClosed {
		m.session.SetErrorToast("workspace discovery unavailable")
		return m.toastExpiryCmd()
	}
	if m.liveOperation != nil || m.session.Run.Running || m.isSwarmOpen() || m.inspectionOperation != nil || m.inspectionDemand.kind != 0 || m.sessionPersistRunning || len(m.sessionPersistQueue) != 0 {
		return m.reloadBusy()
	}
	ctx, cancel := context.WithCancel(m.appContext())
	op := &inspectionOperation{reload: true, ctx: ctx, cancel: cancel, done: make(chan struct{}), key: inspectionKey{live: m.live, generation: m.liveGeneration}}
	m.inspectionOperation = op
	sessionID := m.session.ID
	m.inspectionVisible = nil
	return func() tea.Msg {
		if !op.claimed.CompareAndSwap(false, true) {
			return nil
		}
		defer close(op.done)
		report, err := op.key.live.ReloadDiscovery(ctx)
		return discoveryReloadedMsg{op: op, sessionID: sessionID, report: report, err: err}
	}
}

func (m *UI) reloadBusy() tea.Cmd {
	m.session.SetErrorToast("workspace busy — reload when idle")
	return m.toastExpiryCmd()
}

func (m *UI) receiveReload(msg discoveryReloadedMsg) tea.Cmd {
	op := msg.op
	if op != m.inspectionOperation {
		return nil
	}
	m.inspectionOperation = nil
	defer op.cancel()
	if m.inspectionDemand.kind != 0 {
		return m.resumeInspectionDemand()
	}
	if m.inspectionClosed || op.key.live != m.live || op.key.generation != m.liveGeneration || msg.sessionID != m.session.ID || op.ctx.Err() != nil {
		return nil
	}
	r := msg.report
	switch {
	case errors.Is(msg.err, engine.ErrRuntimeBusy):
		return m.reloadBusy()
	case msg.err != nil:
		m.session.SetErrorToast("reload: " + msg.err.Error())
	case len(r.Diagnostics) > 0:
		m.session.SetErrorToast(fmt.Sprintf("reloaded with %d diagnostics: %s", len(r.Diagnostics), r.Diagnostics[0]))
	default:
		m.session.SetToastTone(fmt.Sprintf("reloaded: %d skills, %d agents, %d hooks, %d instructions", r.Skills, r.Agents, r.Hooks, r.RootInstructions+r.NestedInstructions), toastInfo)
	}
	return m.toastExpiryCmd()
}
