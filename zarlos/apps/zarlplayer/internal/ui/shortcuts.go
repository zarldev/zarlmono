package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Dispatch only after text, authorization and other panel focus guards.
func (m *model) handleMediaKey(key string) (tea.Cmd, bool) {
	switch key {
	case "space":
		return m.action(music.Action{Kind: "toggle"}), true
	case "n":
		return m.action(music.Action{Kind: "next"}), true
	case "p":
		return m.action(music.Action{Kind: "previous"}), true
	case "[":
		return m.action(music.Action{Kind: "seek", Value: max(0, m.playback.PositionMS-5000)}), true
	case "]":
		return m.action(music.Action{Kind: "seek", Value: m.playback.PositionMS + 5000}), true
	case "+", "=":
		return m.action(music.Action{Kind: "volume", Value: int64(min(100, m.playback.Volume+5))}), true
	case "-":
		return m.action(music.Action{Kind: "volume", Value: int64(max(0, m.playback.Volume-5))}), true
	case "x":
		return m.action(music.Action{Kind: "shuffle"}), true
	case "r":
		return m.action(music.Action{Kind: "repeat"}), true
	case "y":
		m.toggleLyrics()
		m.lyricsTick(time.Now())
		return nil, true
	case pageUpKey:
		m.scrollLyrics(-1)
		return nil, true
	case pageDownKey:
		m.scrollLyrics(1)
		return nil, true
	case "ctrl+g":
		m.resumeLyrics()
		return nil, true
	}
	return nil, false
}

// View navigation is identical in the browser and artwork. Selection actions
// (a/e) deliberately remain in the browser, where their target is visible.
func (m *model) handleViewKey(key string) (tea.Cmd, bool) {
	origin := m.overlay
	switch key {
	case "l":
		m.openLibrary()
		m.overlay, m.interactionReturnOverlay = "", ""
	case "c":
		m.jumpToPlaying()
	case "q":
		m.openQueue()
	case "f":
		if origin == artworkOverlayName {
			m.closeOverlay()
		} else {
			m.overlay = artworkOverlayName
			m.lyricsTick(time.Now())
		}
	case "h":
		m.openHelp(origin)
	case "m":
		m.openMenu(origin)
	case "d":
		return m.toggleLogs(), true
	case "/":
		m.openCatalogSearch(origin)
	case "s":
		m.interactionReturnOverlay = origin
		m.overlay = searchName
		m.resetInteractionScroll()
		m.searchHome = m.page == libraryPageName
		m.input = ""
		if m.searchHome {
			m.input = m.homeQuery
		}
	default:
		return nil, false
	}
	return nil, true
}

func (m *model) openHelp(from string) {
	m.interactionReturnOverlay = from
	m.overlay = "help"
	m.resetInteractionScroll()
}

func (m *model) closeOverlay() {
	previous := m.interactionReturnOverlay
	if m.overlay == "menu" {
		previous = m.menu.origin
		m.menu = menuState{}
	}
	m.overlay, m.interactionReturnOverlay = previous, ""
	m.resetInteractionScroll()
}

func (m *model) openQueue() {
	if m.page == queuePageName && m.overlay == "" {
		m.overlay, m.interactionReturnOverlay = "", ""
		return
	}
	m.rememberPage(queuePageName, "", m.capturePage())
	m.overlay, m.interactionReturnOverlay = "", ""
	m.viewGen++
	m.page = queuePageName
	m.albumPane = albumPaneState{}
	m.selected = 0
}

func (m *model) openLibrary() {
	if m.page == libraryPageName && m.overlay == "" {
		m.overlay, m.interactionReturnOverlay = "", ""
		return
	}
	m.rememberPage(libraryPageName, "", m.capturePage())
	m.viewGen++
	m.page = libraryPageName
	m.albumPane = albumPaneState{}
	m.selected = 0
}
