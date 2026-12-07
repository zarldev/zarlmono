package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zkit/db"
)

type introSessionRenamedMsg struct {
	ID    string
	Label string
}

type introSessionDeletedMsg struct{ ID string }

type introDeleteConflictMsg struct{}

type introSessionDeleteFailedMsg struct{ Error string }

type introSessionPinnedMsg struct {
	ID       string
	Pinned   bool
	PinnedAt time.Time
}

func ensureSessionWorkspace(ctx context.Context, store *db.Store, id, workspace string) error {
	record, err := store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if record.Workspace != workspace {
		return fmt.Errorf("session %q belongs to workspace %q", id, record.Workspace)
	}
	return nil
}

type introSessionPinFailedMsg struct{ Error string }

type introSessionRenameFailedMsg struct{ Error string }

func (m *UI) renameIntroSession(id, label string) tea.Cmd {
	label = normalizeSessionLabel(label)
	if m.settings == nil || m.settings.Store == nil {
		return func() tea.Msg { return introSessionRenameFailedMsg{Error: "session store unavailable"} }
	}
	store := m.settings.Store
	ctx := m.appContext()
	workspace := m.settings.WorkspaceRoot()
	return func() tea.Msg {
		if err := ensureSessionWorkspace(ctx, store, id, workspace); err != nil {
			return introSessionRenameFailedMsg{Error: err.Error()}
		}
		if err := store.RenameSession(ctx, id, label); err != nil {
			return introSessionRenameFailedMsg{Error: err.Error()}
		}
		return introSessionRenamedMsg{ID: id, Label: label}
	}
}

func (m *UI) openIntroDeleteConfirmation(id string) {
	record, version, err := m.settings.Store.GetSessionWithVersion(m.appContext(), id)
	if errors.Is(err, db.ErrNotFound) {
		m.refreshDeleteConflict()
		return
	}
	if err != nil {
		m.intro.err = err.Error()
		return
	}
	if record.Workspace == "" || record.Workspace != m.settings.WorkspaceRoot() {
		m.refreshDeleteConflict()
		return
	}
	label := introSessionDisplayLabel(savedSessionSummary(record))
	m.overlay.push(newDeleteSessionConfirmDialog(actionDeleteSession{id: id, version: version}, label))
}

func (m *UI) refreshDeleteConflict() {
	p := m.intro
	if p == nil {
		return
	}
	p.err = "Session changed or disappeared. Nothing was deleted. Review the session list before trying again."
	sessions, err := listPickerSessions(m.appContext(), m.settings.Store)
	if err != nil {
		p.err += " Refresh: " + err.Error()
		return
	}
	selected, _ := p.selectedSession()
	p.sessions = sessions
	p.rebuildSessionSearch(selected.ID, p.cursor)
	if len(sessions) == 0 {
		p.focusPrompt()
	}
}

func (m *UI) deleteIntroSession(confirmed actionDeleteSession) tea.Cmd {
	ctx := m.appContext()
	settings := m.settings
	return func() tea.Msg {
		if err := settings.Store.DeleteSessionVersioned(ctx, confirmed.id, confirmed.version); err != nil {
			if errors.Is(err, db.ErrCheckpointConflict) {
				return introDeleteConflictMsg{}
			}
			return introSessionDeleteFailedMsg{Error: err.Error()}
		}
		if err := clearActiveSession(ctx, settings, confirmed.id); err != nil {
			return introSessionDeleteFailedMsg{Error: err.Error()}
		}
		return introSessionDeletedMsg{ID: confirmed.id}
	}
}

func (m *UI) setIntroSessionPinned(id string, pinned bool) tea.Cmd {
	if m.settings == nil || m.settings.Store == nil {
		return func() tea.Msg { return introSessionPinFailedMsg{Error: "session store unavailable"} }
	}
	pinnedAt := time.Time{}
	if pinned {
		pinnedAt = time.Now()
	}
	store := m.settings.Store
	ctx := m.appContext()
	workspace := m.settings.WorkspaceRoot()
	return func() tea.Msg {
		if err := ensureSessionWorkspace(ctx, store, id, workspace); err != nil {
			return introSessionPinFailedMsg{Error: err.Error()}
		}
		if err := store.SetSessionPinned(ctx, id, pinned, pinnedAt); err != nil {
			return introSessionPinFailedMsg{Error: err.Error()}
		}
		return introSessionPinnedMsg{ID: id, Pinned: pinned, PinnedAt: pinnedAt}
	}
}

func (m *UI) applyIntroSessionRenamed(msg introSessionRenamedMsg) {
	if m.intro == nil {
		return
	}
	for index := range m.intro.sessions {
		if m.intro.sessions[index].ID == msg.ID {
			m.intro.sessions[index].Label = msg.Label
			m.intro.sessions[index].LabelManual = true
			break
		}
	}
	m.intro.err = ""
	selected, _ := m.intro.selectedSession()
	m.intro.rebuildSessionSearch(selected.ID, 0)
}

func (m *UI) applyIntroSessionDeleted(msg introSessionDeletedMsg) {
	if m.intro == nil {
		return
	}
	selected, _ := m.intro.selectedSession()
	fallback := m.intro.cursor
	for index := range m.intro.sessions {
		if m.intro.sessions[index].ID != msg.ID {
			continue
		}
		m.intro.sessions = append(m.intro.sessions[:index], m.intro.sessions[index+1:]...)
		break
	}
	m.intro.err = ""
	m.intro.rebuildSessionSearch(selected.ID, fallback)
	if len(m.intro.sessions) == 0 {
		m.intro.focusPrompt()
	}
}

func (m *UI) applyIntroSessionPinned(msg introSessionPinnedMsg) {
	if m.intro == nil {
		return
	}
	for index := range m.intro.sessions {
		if m.intro.sessions[index].ID != msg.ID {
			continue
		}
		m.intro.sessions[index].Pinned = msg.Pinned
		m.intro.sessions[index].PinnedAt = msg.PinnedAt
		break
	}
	m.intro.sortSessions()
	m.intro.err = ""
}
