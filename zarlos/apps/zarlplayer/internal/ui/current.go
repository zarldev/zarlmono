package ui

import (
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func playlistHeading(id string, playlist music.Playlist) string {
	if strings.HasPrefix(playlist.ID, "spotify:album:") || strings.HasPrefix(id, "spotify:album:") {
		for _, track := range playlist.Tracks {
			if track.Artist != "" && track.Album != "" {
				return track.Artist + " - " + track.Album
			}
		}
	}
	return playlistText(playlist.Name)
}

func (m *model) centeredLine(b uv.Screen, y int, text string, c theme.Color) {
	text = ansi.Truncate(tableText(text), m.width, "")
	m.boldLine(b, max(0, (m.width-ansi.StringWidth(text))/2), y, m.width, text, c)
}

func (m *model) jumpToPlaying() {
	state := m.readPlayback()
	if state.Track.URI == "" {
		m.status = nothingPlayingMessage
		return
	}
	tracks, index := []music.Track{state.Track}, 0
	if service, ok := m.service.(interface{ PlayingContext() ([]music.Track, int) }); ok {
		tracks, index = service.PlayingContext()
	}
	if index < 0 || index >= len(tracks) {
		m.status = currentTrackUnavailable
		return
	}
	if len(browsableTracks(tracks[index:index+1])) == 0 {
		m.status = currentTrackUnavailable
		return
	}
	selected := len(browsableTracks(tracks[:index]))
	visible := browsableTracks(tracks)
	if selected >= len(visible) {
		m.status = currentTrackUnavailable
		return
	}
	m.rememberPage(pageTracks, "", m.capturePage())
	m.overlay, m.interactionReturnOverlay = "", ""
	m.viewGen++
	m.page, m.playlistID, m.playlist = pageTracks, "", "now playing"
	m.currentContext = true
	if m.playingName != "" {
		m.playlist = m.playingName
	}
	m.tracks, m.selected, m.playback = visible, selected, state
	m.status = ""
	m.refreshError = ""
	m.commandError = ""
	m.requestStatus = music.RequestStatus{}
}
