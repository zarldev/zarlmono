package tui

import (
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zkit/db"
)

type introSessionRenamedMsg struct {
	ID    string
	Label string
}

type introSessionDeletedMsg struct{ ID string }

type introSessionConflictMsg string

const (
	deleteConflict   introSessionConflictMsg = "Session changed or disappeared. Nothing was deleted. Review the session list before trying again."
	metadataConflict introSessionConflictMsg = "Session changed or disappeared. Your edit was not applied. Review the session list before trying again."
)

type introSessionDeleteFailedMsg struct{ Error string }

type introSessionPinnedMsg struct {
	ID       string
	Pinned   bool
	PinnedAt time.Time
}

type introSessionPinFailedMsg struct{ Error string }

type introSessionRenameFailedMsg struct{ Error string }

func (m *UI) renameIntroSession(id string, observed db.SessionLabel, label string) tea.Cmd {
	label = normalizeSessionLabel(label)
	if m.settings == nil || m.settings.Store == nil {
		return func() tea.Msg { return introSessionRenameFailedMsg{Error: "session store unavailable"} }
	}
	store := m.settings.Store
	ctx := m.appContext()
	workspace := m.settings.WorkspaceRoot()
	return func() tea.Msg {
		if err := store.RenameSessionIfUnchanged(ctx, workspace, id, observed, label); err != nil {
			if errors.Is(err, db.ErrSessionMetadataConflict) {
				return metadataConflict
			}
			return introSessionRenameFailedMsg{Error: err.Error()}
		}
		return introSessionRenamedMsg{ID: id, Label: label}
	}
}

func (m *UI) openIntroDeleteConfirmation(id string) {
	record, version, err := m.settings.Store.GetSessionWithVersion(m.appContext(), id)
	if errors.Is(err, db.ErrNotFound) {
		m.refreshSessionConflict(deleteConflict)
		return
	}
	if err != nil {
		m.intro.err = err.Error()
		return
	}
	if record.Workspace == "" || record.Workspace != m.settings.WorkspaceRoot() {
		m.refreshSessionConflict(deleteConflict)
		return
	}
	label := introSessionDisplayLabel(savedSessionSummary(record))
	m.overlay.push(newDeleteSessionConfirmDialog(actionDeleteSession{id: id, version: version}, label))
}

func (m *UI) refreshSessionConflict(notice introSessionConflictMsg) {
	p := m.intro
	if p == nil {
		return
	}
	p.err = string(notice)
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
	store := m.settings.Store
	workspace := m.settings.WorkspaceRoot()
	return func() tea.Msg {
		if err := store.DeleteSessionAndClearActiveVersioned(ctx, workspace, confirmed.id, confirmed.version); err != nil {
			if errors.Is(err, db.ErrCheckpointConflict) {
				return deleteConflict
			}
			return introSessionDeleteFailedMsg{Error: err.Error()}
		}
		return introSessionDeletedMsg{ID: confirmed.id}
	}
}

func (m *UI) setIntroSessionPinned(id string, observed db.SessionPin) tea.Cmd {
	pinned := !observed.Pinned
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
		if err := store.ToggleSessionPinIfUnchanged(ctx, workspace, id, observed, pinnedAt); err != nil {
			if errors.Is(err, db.ErrSessionMetadataConflict) {
				return metadataConflict
			}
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
