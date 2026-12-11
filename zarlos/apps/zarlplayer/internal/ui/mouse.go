package ui

import tea "charm.land/bubbletea/v2"

// browserViewportKey prevents a manual viewport from leaking into another
// account, page, collection, query, order or selected album's song list.
type browserViewportKey struct {
	page, account, entity, query string
	generation                   uint64
	order                        browseSort
}

type browserViewport struct {
	key    browserViewportKey
	start  int
	manual bool
}

func (m *model) browserViewportKey(slot int) browserViewportKey {
	key := browserViewportKey{page: m.page, account: m.playback.Account, generation: m.viewGen}
	switch m.page {
	case pageLibrary:
		key.query = m.homeQuery
		if slot > 0 {
			key.order = m.homeSort[slot-1]
		}
	case catalogSearchPage:
		key.query = m.catalog.query
	case pageArtist:
		key.entity, key.generation, key.order = m.artistID, m.artistViewGen, m.artistSort
		if slot == 1 {
			key.entity = m.artistSelectionID()
		}
	case pageTracks:
		key.entity = m.playlistID
	case pageSavedSearch:
		key.query = m.searchQuery
	}
	return key
}

// browserStart is pure: rendering and hit testing share the same clamped start.
func (m *model) browserStart(slot, total, selected, visible int) int {
	s := m.browserViewports[slot]
	if s.manual && s.key == m.browserViewportKey(slot) {
		return max(0, min(s.start, max(0, total-visible)))
	}
	return ViewportStart(total, selected, visible)
}

func (m *model) mouseWheel(event tea.MouseWheelMsg) tea.Cmd {
	if !m.mouseInScreen(event.X, event.Y) {
		return nil
	}
	if m.wheelLyrics(event) || m.wheelReadOnlyPanel(event) {
		return nil
	}
	if !m.mouseBrowserVisible() {
		return nil
	}
	var direction int
	switch event.Button {
	case tea.MouseWheelUp:
		direction = -1
	case tea.MouseWheelDown:
		direction = 1
	default:
		return nil
	}
	for _, pane := range m.browserPanes() {
		if !pane.contains(event.X, event.Y) || pane.total == 0 {
			continue
		}
		start := m.browserStart(pane.slot, pane.total, pane.selected, pane.h)
		start = max(0, min(start+3*direction, max(0, pane.total-pane.h)))
		m.browserViewports[pane.slot] = browserViewport{m.browserViewportKey(pane.slot), start, true}
		m.mouseNavigation()
		if direction > 0 {
			return m.mouseNextPage(pane, start+pane.h-1)
		}
		return nil
	}
	return nil
}

func (m *model) mouseNextPage(pane browserPane, end int) tea.Cmd {
	switch {
	case m.page == catalogSearchPage:
		m.catalog.pagingError, m.catalog.pageArmed = false, true
		return m.nextCatalogPageAt(pane.slot, end)
	case m.page == pageArtist && pane.slot == 0:
		m.artistNavCount++
		return m.nextArtistPageAt(end)
	default:
		return nil
	}
}

// Read-only panels may scroll, but mouse input never selects a menu/consent
// action or enters text, and no wheel event reaches the browser beneath them.
func (m *model) wheelReadOnlyPanel(event tea.MouseWheelMsg) bool {
	if m.splash || m.logs.active || (m.overlay != overlayHelp && m.overlay != overlayError) {
		return false
	}
	top, rows := m.interactionTop(), m.interactionRows()
	if event.X < 1 || event.X >= m.width-1 || event.Y <= top || event.Y >= top+rows-1 {
		return false
	}
	switch event.Button {
	case tea.MouseWheelUp:
		m.scrollInteraction(-3)
	case tea.MouseWheelDown:
		m.scrollInteraction(3)
	default:
		return false
	}
	return true
}

func (m *model) mouseInScreen(x, y int) bool {
	return x >= 0 && y >= 0 && x < m.width && y < m.height
}

func (m *model) mouseClick(event tea.MouseClickMsg) tea.Cmd {
	if event.Button != tea.MouseLeft || !m.mouseInScreen(event.X, event.Y) || !m.mouseBrowserVisible() {
		return nil
	}
	for _, pane := range m.browserPanes() {
		if event.Y == pane.heading && event.X >= pane.x && event.X < pane.x+pane.w {
			if m.focusBrowserPane(pane.slot) {
				m.mouseNavigation()
			}
			return nil
		}
		if !pane.contains(event.X, event.Y) {
			continue
		}
		start := m.browserStart(pane.slot, pane.total, pane.selected, pane.h)
		index := start + event.Y - pane.y
		if index >= pane.total {
			return nil // rendered padding is not an item
		}
		activate := m.browserPaneFocused(pane.slot) && index == pane.selected
		if !m.focusBrowserPane(pane.slot) {
			return nil
		}
		if m.page == pageArtist && pane.slot == 1 {
			m.albumPane.song = index
		} else {
			m.selected = index
			if m.page == pageArtist {
				m.artistNavCount++
			}
		}
		m.browserViewports[pane.slot] = browserViewport{m.browserViewportKey(pane.slot), start, true}
		m.mouseNavigation()
		if activate {
			return m.activate()
		}
		return nil
	}
	return nil
}

func (m *model) mouseBrowserVisible() bool {
	return !m.splash && !m.logs.active && m.overlay == "" && m.width >= 3 && m.height >= 4
}

func (m *model) mouseNavigation() {
	m.navigationEpoch++
	m.historyAlbumCursor = nil
}

func (m *model) browserPaneFocused(slot int) bool {
	switch m.page {
	case pageLibrary:
		return m.homeColumn == slot
	case catalogSearchPage:
		return m.catalog.column == slot
	case pageArtist:
		return m.albumPane.focused == (slot == 1)
	default:
		return true
	}
}

func (m *model) focusBrowserPane(slot int) bool {
	switch m.page {
	case pageLibrary:
		if m.homeColumn != slot {
			m.homeColumn, m.selected = slot, 0
		}
	case catalogSearchPage:
		if m.catalog.column != slot {
			m.catalog.column, m.selected = slot, 0
		}
	case pageArtist:
		if slot == 1 && len(m.albumSongs()) == 0 {
			return false
		}
		m.albumPane.focused = slot == 1
	}
	return true
}

func (m *model) followKeyboardSelection(key string) {
	switch key {
	case "j", "k", "up", "down", "left", "right", tabKey, shiftTabKey, artistPickerEnter:
		m.browserViewports = [3]browserViewport{}
	}
}
