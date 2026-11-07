package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type menuState struct {
	index  int
	origin string
}

type menuEntry struct {
	id, label, disabled string
}

func (m *model) openMenu(from string) {
	m.menu = menuState{origin: from}
	m.overlay = overlayMenu
	m.interactionReturnOverlay = ""
	m.resetInteractionScroll()
}

func (m *model) menuEntries() []menuEntry {
	entries := []menuEntry{
		{id: "connect", label: "Connect playback"},
		{id: "library-auth", label: "Authorize saved library"},
		{id: "refresh", label: "Refresh " + strings.ToLower(m.page)},
		{id: weeklyPolicyName, label: "Mark playlist for weekly validation"},
		{id: "open-uri", label: "Open Spotify URI"},
		{id: "lyrics-source", label: "Lyrics source"},
		{id: lyricsAdvanceAction, label: "Lyrics earlier (100ms)"},
		{id: lyricsDelayAction, label: "Lyrics later (100ms)"},
		{id: lyricsResetAction, label: "Reset lyrics delay"},
		{id: "errors", label: "Error details"},
		{id: "catalog-search", label: "Search Spotify catalog"},
	}
	entries[6].label = fmt.Sprintf("Lyrics earlier (100ms; current %+dms)", m.lyrics.delayMS)
	entries[7].label = fmt.Sprintf("Lyrics later (100ms; current %+dms)", m.lyrics.delayMS)
	entries[8].label = fmt.Sprintf("Reset lyrics delay (current %+dms)", m.lyrics.delayMS)
	if m.options.Demo {
		entries[0].disabled = "unavailable in demo mode"
		entries[1].disabled = "unavailable in demo mode"
	}
	if entries[1].disabled == "" && !m.playback.Ready {
		entries[1].disabled = "connect playback first"
	}
	if entries[1].disabled == "" && m.libraryAuth != nil {
		entries[1].disabled = "previous authorization still closing"
	}
	if entries[1].disabled == "" {
		if _, ok := m.service.(interface {
			AuthorizeSavedLibrary(context.Context, func(string)) error
		}); !ok {
			entries[1].disabled = "service does not support saved library authorization"
		}
	}
	switch {
	case m.page != pageLibrary && m.page != pageTracks && m.page != pageArtist:
		entries[2].disabled = "no refreshable view"
	case m.page == pageArtist && m.artistRefreshPending || m.page == pageTracks && m.pollPending:
		entries[2].disabled = "refresh already pending"
	case m.page == pageTracks && m.playlistURI() == "":
		entries[2].disabled = "no browsed collection"
	}
	if m.page != pageTracks || !strings.HasPrefix(m.playlistID, "spotify:playlist:") {
		entries[3].disabled = "browse a Spotify playlist first"
	}
	switch {
	case !m.lyrics.wantsLyrics():
		entries[5].disabled = "show lyrics first"
	case !m.playback.Ready || !validLyricsURI(m.playback.Track.URI):
		entries[5].disabled = "playback with lyrics required"
	case !m.lyricsFallbackAvailable():
		entries[5].disabled = "LRCLIB fallback unavailable"
	case m.lyrics.consentPending:
		entries[5].disabled = "lyrics preference update pending"
	}
	delayReason := ""
	switch {
	case !m.lyrics.wantsLyrics():
		delayReason = "show lyrics first"
	case !m.playback.Ready || !validLyricsURI(m.playback.Track.URI):
		delayReason = "playback with lyrics required"
	case m.lyrics.status != readyState || m.lyrics.uri != m.playback.Track.URI || m.lyrics.account != m.playback.Account:
		delayReason = "lyrics not ready for current track"
	case !m.lyrics.document.Synced || m.lyrics.document.Instrumental:
		delayReason = "synchronized lyrics required"
	}
	for i := 6; i <= 8; i++ {
		entries[i].disabled = delayReason
	}
	if !m.hasErrorDetails() {
		entries[9].disabled = "no error details for current view"
	}
	return entries
}

func (m *model) hasErrorDetails() bool {
	switch m.page {
	case pageLibrary:
		_, detail := m.savedFailure()
		return m.requestStatus.HTTPStatus != 0 || detail != ""
	case pageTracks:
		return m.refreshError != ""
	case pageArtist:
		return m.requestStatus.HTTPStatus != 0
	}
	return false
}

func (m *model) handleMenuKey(key string) tea.Cmd {
	entries := m.menuEntries()
	switch key {
	case keyEsc, keyBackspace:
		m.closeOverlay()
	case "j", artistPickerDown:
		m.menu.index = min(len(entries)-1, m.menu.index+1)
	case "k", "up":
		m.menu.index = max(0, m.menu.index-1)
	case "home":
		m.menu.index = 0
	case "end":
		m.menu.index = len(entries) - 1
	case pageDownKey:
		m.menu.index = min(len(entries)-1, m.menu.index+max(1, m.interactionRows()-2))
	case pageUpKey:
		m.menu.index = max(0, m.menu.index-max(1, m.interactionRows()-2))
	case artistPickerEnter:
		if m.interactionRows() < 3 || m.width < 4 {
			m.status = "enlarge the terminal to select a menu action"
			return nil
		}
		if m.menu.index < 0 || m.menu.index >= len(entries) || entries[m.menu.index].disabled != "" {
			return nil
		}
		switch entries[m.menu.index].id {
		case "connect":
			m.interactionReturnOverlay = overlayMenu
			return m.startPlaybackConnection()
		case "library-auth":
			m.libraryAuthErr = nil
			m.overlay = overlayLibraryAuthConfirm
			m.interactionReturnOverlay = overlayMenu
			m.resetInteractionScroll()
		case "refresh":
			return m.refreshCurrent()
		case weeklyPolicyName:
			return m.action(music.Action{Kind: weeklyPolicyName, Track: music.Track{URI: m.playlistID}})
		case "open-uri":
			m.overlay = openKind
			m.interactionReturnOverlay = overlayMenu
			m.input = ""
			m.resetInteractionScroll()
		case "lyrics-source":
			m.overlay = m.menu.origin
			cmd := m.openLyricsConsent()
			if m.overlay == overlayLyricsConsent {
				m.interactionReturnOverlay = overlayMenu
			} else {
				m.overlay = overlayMenu
				m.interactionReturnOverlay = ""
			}
			return cmd
		case "catalog-search":
			m.openCatalogSearch(overlayMenu)
		case lyricsAdvanceAction, lyricsDelayAction, lyricsResetAction:
			key := map[string]string{lyricsAdvanceAction: ",", lyricsDelayAction: ".", lyricsResetAction: "0"}[entries[m.menu.index].id]
			m.adjustLyricsDelay(key)
		case "errors":
			m.openErrorDetails()
			if m.overlay == overlayError {
				m.interactionReturnOverlay = overlayMenu
			}
		}
	}
	return nil
}

func (m *model) startPlaybackConnection() tea.Cmd {
	if m.passwordlessSession() {
		m.cancelAuth()
		m.overlay = overlayAuth
		m.resetInteractionScroll()
		m.busy = true
		ctx, cancel := context.WithTimeout(m.ctx, 5*time.Minute)
		m.authCancel = cancel
		return m.connect("", ctx, m.authGen)
	}
	m.overlay = overlayPass
	m.resetInteractionScroll()
	m.phase = 0
	m.passphrase = ""
	m.input = ""
	return nil
}

func (m *model) refreshCurrent() tea.Cmd {
	if m.page == pageArtist && !m.artistRefreshPending {
		return m.refreshArtistAlbums()
	}
	if m.page == pageLibrary {
		m.busy = true
		return m.libraryCommandWithPolicy(loadLibraryKind, m.viewGen, music.Revalidate)
	}
	if m.page == pageTracks && m.playlistURI() != "" && !m.pollPending {
		m.pollPending = true
		m.lastPoll = time.Now()
		m.busy = true
		return m.open(m.playlistURI(), true, pollRequestKind, m.viewGen)
	}
	return nil
}

func (m *model) openErrorDetails() {
	switch m.page {
	case pageLibrary:
		if m.requestStatus.HTTPStatus != 0 {
			m.detailTitle = "Spotify request status"
			m.detailError = m.requestStatusDetails(time.Now())
			m.overlay = overlayError
		} else {
			m.openSavedError()
		}
	case pageTracks:
		if m.refreshError != "" {
			m.detailTitle = "playlist refresh error"
			m.detailError = m.refreshError
			m.overlay = overlayError
		}
	case pageArtist:
		if m.requestStatus.HTTPStatus != 0 {
			m.detailTitle = "Spotify request status"
			m.detailError = m.requestStatusDetails(time.Now())
			m.overlay = overlayError
		}
	}
	if m.overlay == overlayError {
		m.resetInteractionScroll()
	}
}
