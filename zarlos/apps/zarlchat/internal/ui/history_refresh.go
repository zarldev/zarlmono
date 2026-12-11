package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"
)

type historyResult struct {
	generation uint64
	chatID     string
	manual     bool
	err        error
}

// refreshHistory schedules at most one quiet overlap request per opened chat in
// this foreground session. Explicit r can retry; it is not a recurring poll loop.
func (m *Model) refreshHistory(manual bool) tea.Cmd {
	source, ok := m.backend.(interface {
		RefreshHistory(context.Context, string) error
	})
	if !ok || m.options.Demo || m.quitting || m.ctx.Err() != nil || m.current == "" || m.overlay != "" || m.picker != nil || m.imageOpen || m.cancelHistory != nil {
		return nil
	}
	if !m.state.Connected || m.state.Busy {
		if manual {
			m.status, m.statusError = "History refresh needs a linked connection", true
		}
		return nil
	}
	for _, conversation := range m.chats {
		if conversation.ID == m.current && conversation.Private {
			if manual {
				m.status, m.statusError = "Privacy-mode history stays on the phone", true
			}
			return nil
		}
	}
	if !manual && (m.focus == focusSearch || m.historyRequested[m.current]) {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelHistory = cancel
	m.historyGeneration++
	generation, chatID := m.historyGeneration, m.current
	m.historyRequested[chatID] = true
	if manual {
		m.status, m.statusError = "Requesting earlier phone history…", false
	}
	return func() tea.Msg {
		return historyResult{generation: generation, chatID: chatID, manual: manual, err: source.RefreshHistory(ctx, chatID)}
	}
}

func (m *Model) stopHistoryRefresh() {
	m.historyGeneration++
	if m.cancelHistory != nil {
		m.cancelHistory()
		m.cancelHistory = nil
	}
}

func (m *Model) acceptHistory(msg historyResult) {
	if msg.generation != m.historyGeneration {
		return
	}
	m.stopHistoryRefresh()
	m.refresh()
	if !msg.manual || msg.chatID != m.current || m.quitting {
		return
	}
	m.statusError = msg.err != nil
	if msg.err != nil {
		m.status = "Phone history unavailable · r to retry when phone is online"
	} else {
		m.status = "Phone history requested · reactions update if supplied"
	}
}
