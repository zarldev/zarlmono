package ui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Startup selection is a browsing hint, not a playback or session restore.
type lastSelectionResult struct {
	selection music.PlaybackSelection
	state     music.State
	gen       uint64
	epoch     uint64
	account   string
}

func (m *model) loadLastSelection(gen, epoch uint64, account string) tea.Cmd {
	ctx, service := m.ctx, m.service
	return func() tea.Msg {
		result, err := service.Get(ctx, music.COLLECTION, "last-played", music.Query{Policy: music.LocalOnly, Parts: music.Metadata})
		msg := lastSelectionResult{gen: gen, epoch: epoch, account: account}
		if err == nil {
			msg.state = result.State.State
			msg.selection, _ = result.Value.(music.PlaybackSelection)
		}
		return msg
	}
}

func (m *model) receiveLastSelection(v lastSelectionResult) {
	if v.gen != m.viewGen || v.epoch != m.navigationEpoch || m.page != libraryPageName || m.selected != 0 || m.homeColumn != 0 || m.homeQuery != "" || m.overlay != "" || m.logs.active || v.state == music.Unavailable {
		return
	}
	// A known account at Init cannot be applied to a different current session.
	if account := m.service.Snapshot().Account; v.account != "" && account != "" && account != v.account {
		return
	}
	p := v.selection
	if p.TrackURI == "" || p.Index < 0 || p.Index >= len(p.Tracks) || p.Tracks[p.Index].URI != p.TrackURI {
		return
	}
	visible := browsableTracks(p.Tracks)
	if len(visible) == 0 || len(browsableTracks(p.Tracks[p.Index:p.Index+1])) == 0 {
		return // never substitute another occurrence or an unsupported row
	}
	index := len(browsableTracks(p.Tracks[:p.Index]))
	m.rememberPage(tracksPageName, p.ContextID, m.capturePage())
	m.tracks = music.CloneTracks(visible)
	m.selected = index
	m.playlist = p.ContextName
	if m.playlist == "" {
		m.playlist = "last played"
	}
	m.playlistID = ""
	if music.ValidSpotifyURI(p.ContextID, "album") || music.ValidSpotifyURI(p.ContextID, "playlist") {
		m.playlistID = p.ContextID
	}
	m.page = tracksPageName
	m.viewGen++
	m.status, m.commandError, m.refreshError = "", "", ""
}
