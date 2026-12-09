package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	overlayArtistPicker  = "artist-picker"
	artistPickerDown     = "down"
	artistPickerUp       = "up"
	artistPickerPageDown = "pgdown"
	artistPickerPageUp   = "pgup"
	artistPickerEnter    = "enter"
)

type artistChoiceResult struct {
	gen, request            uint64
	page, viewURI, trackURI string
	selected                int
	choices                 []music.Artist
	err                     error
}

func (m *model) jumpArtist() tea.Cmd {
	if m.page == pageLibrary {
		rows := m.homeRows(m.homeColumn)
		if m.selected < 0 || m.selected >= len(rows) {
			m.status = "select an artist or a track to open its artist"
			return nil
		}
		row := rows[m.selected]
		if m.homeColumn == 1 && music.ValidSpotifyURI(row.ID, "artist") && strings.TrimSpace(row.Name) != "" {
			return m.openArtist(music.Artist{URI: row.ID, Name: row.Name})
		}
		if m.homeColumn == 2 && len(row.ArtistIDs) == 1 && music.ValidSpotifyURI(row.ArtistIDs[0], "artist") {
			return m.openArtist(music.Artist{URI: row.ArtistIDs[0], Name: row.Artist})
		}
		m.status = "select an artist or a track to open its artist"
		return nil
	}
	t, ok := m.currentTrack()
	if !ok || !music.ValidSpotifyURI(t.URI, "track") {
		m.status = "select a track to open its artist"
		return nil
	}
	m.artistChoiceRequest++
	result := artistChoiceResult{gen: m.viewGen, request: m.artistChoiceRequest, page: m.page, viewURI: m.playlistID, trackURI: t.URI, selected: m.selected}
	return func() tea.Msg {
		r, err := m.service.Get(m.ctx, music.TRACK, t.URI, music.Query{Policy: music.Revalidate, Parts: music.Metadata})
		result.err = err
		if err == nil {
			if d, ok := r.Value.(music.TrackDetails); ok {
				result.choices = music.VerifiedArtists(d.Artists)
			} else {
				result.err = music.ErrUnsupported
			}
		}
		return result
	}
}

func (m *model) receiveArtistChoices(v artistChoiceResult) tea.Cmd {
	t, ok := m.currentTrack()
	if !ok || m.overlay != "" || m.viewGen != v.gen || m.artistChoiceRequest != v.request || m.page != v.page || m.playlistID != v.viewURI || m.selected != v.selected || t.URI != v.trackURI {
		return nil
	}
	if v.err != nil {
		m.status = "credited artists unavailable"
		if code := httpFailureCode(v.err.Error()); code != "" {
			m.status += " (HTTP " + code + ")"
		}
		return nil
	}
	switch len(v.choices) {
	case 0:
		m.status = "no verified credited artist for this track"
	case 1:
		return m.openArtist(v.choices[0])
	default:
		m.artistChoices = music.VerifiedArtists(v.choices)
		m.artistChoiceIndex = 0
		m.overlay = overlayArtistPicker
	}
	return nil
}

func (m *model) openArtist(a music.Artist) tea.Cmd {
	if !music.ValidSpotifyURI(a.URI, "artist") || strings.TrimSpace(a.Name) == "" {
		m.status = "no verified credited artist for this track"
		return nil
	}
	m.cancelSearchNavigation()
	if m.page == pageArtist && m.artistID == a.URI {
		m.overlay = ""
		return nil
	}
	origin := m.capturePage()
	if origin.overlay == overlayArtistPicker {
		origin.overlay = ""
	}
	m.rememberPage(pageArtist, a.URI, origin)
	m.overlay = ""
	m.artistChoices = nil
	m.viewGen++
	m.page, m.artistID, m.artistName = pageArtist, a.URI, a.Name
	return m.loadArtistAlbums()
}

func (m *model) handleArtistPicker(key string) tea.Cmd {
	switch key {
	case "j", artistPickerDown:
		m.artistChoiceIndex = min(len(m.artistChoices)-1, m.artistChoiceIndex+1)
	case "k", artistPickerUp:
		m.artistChoiceIndex = max(0, m.artistChoiceIndex-1)
	case artistPickerPageDown:
		m.artistChoiceIndex = min(len(m.artistChoices)-1, m.artistChoiceIndex+max(1, m.interactionRows()-2))
	case artistPickerPageUp:
		m.artistChoiceIndex = max(0, m.artistChoiceIndex-max(1, m.interactionRows()-2))
	case artistPickerEnter:
		if m.artistChoiceIndex >= 0 && m.artistChoiceIndex < len(m.artistChoices) {
			return m.openArtist(m.artistChoices[m.artistChoiceIndex])
		}
	}
	return nil
}
