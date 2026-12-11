package ui

import (
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func (m *model) libraryCommand(kind string, gen uint64) tea.Cmd {
	return m.libraryCommandWithPolicy(kind, gen, music.PreferLocal)
}

func (m *model) libraryCommandWithPolicy(kind string, gen uint64, policy music.ReadPolicy) tea.Cmd {
	return func() tea.Msg {
		r, err := m.service.Get(m.ctx, music.COLLECTION, "saved", music.Query{Policy: policy, Parts: music.Metadata})
		result := loaded{kind: kind, gen: gen, err: err, updated: r.Updated}
		playlistProblem := false
		if c, ok := r.Value.(music.CollectionDetails); ok {
			result.library, result.collections, result.hasCollections = c.Playlists, c.Collections, true
			if c.PlaylistProblem != nil {
				result.err = music.ProblemError{Problem: *c.PlaylistProblem}
				playlistProblem = true
			}
		} else if err == nil {
			result.err = music.ErrUnsupported
		}
		if p := r.State.RefreshProblem; p != nil {
			result.requestStatus = requestStatusFromProblem(p, "saved library")
			if !playlistProblem && (result.err != nil || r.State.State == music.Unavailable) {
				result.err = music.ProblemError{Problem: *p}
			}
		}
		// Legacy results can lack a playlist component; a pending saved column
		// must not make a verified empty playlist list appear to be loading.
		if r.State.State == music.Pending && result.err == nil && len(result.library) == 0 && r.State.RefreshProblem == nil &&
			result.collections.ArtistState != loadingState && result.collections.AlbumState != loadingState {
			result.err = music.ProblemError{Problem: music.Problem{Status: loadingPlaylistsMessage}}
		} else if result.err != nil && result.hasCollections {
			var problem music.ProblemError
			if !errors.As(result.err, &problem) {
				result.err = music.ProblemError{Problem: music.Problem{Status: "saved playlists unavailable"}}
			}
		}
		return result
	}
}

func (m *model) selectedHomeID() string {
	if m.page != libraryPageName {
		return ""
	}
	rows := m.homeRows(m.homeColumn)
	if m.selected >= 0 && m.selected < len(rows) {
		return rows[m.selected].ID
	}
	return ""
}
func (m *model) keepHomeID(id string) {
	if m.page != libraryPageName {
		return
	}
	for i, row := range m.homeRows(m.homeColumn) {
		if id != "" && row.ID == id {
			m.selected = i
			return
		}
	}
	m.clamp()
}
