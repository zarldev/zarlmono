package ui

import (
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// cancelSearchNavigation fences results and cancels either search phase when
// an explicit new destination supersedes it, including an already-current page.
func (m *model) cancelSearchNavigation() {
	if m.pendingNavigationGen != 0 || m.catalog.pending {
		m.viewGen++
		m.pendingNavigationGen, m.busy = 0, false
		m.status = ""
	}
	m.catalog.pageArmed = false
	m.cancelCatalogSearch()
}

// openSearch is shared by s, its compatibility alias, and the menu. Opening a
// new editor supersedes any search navigation already waiting on a result.
func (m *model) openSearch(from string) {
	m.cancelSearchNavigation()
	m.interactionReturnOverlay, m.overlay = from, searchName
	m.resetInteractionScroll()
	m.searchHome = m.page == pageLibrary
	m.input = ""
	switch m.page {
	case pageLibrary:
		m.input = m.homeQuery
	case pageSavedSearch:
		m.input = m.searchQuery
	case catalogSearchPage:
		m.input = m.catalog.query
	}
}

func (m *model) submitSearch(value string, origin *pageLocation) tea.Cmd {
	if value == "" {
		if m.searchHome {
			m.homeQuery, m.selected = "", 0
		}
		m.closeOverlay()
		return nil
	}
	query, err := music.ParseCatalogQuery(value, 0)
	if err != nil {
		m.input, m.status = value, err.Error()
		return nil
	}
	if m.service.Snapshot().Account != m.playback.Account {
		m.input, m.status = value, "Account changed · search again"
		return nil
	}
	m.cancelCatalogSearch()
	m.overlay, m.interactionReturnOverlay = "", ""
	m.viewGen++
	m.pendingNavigationGen = 0
	m.commandError = ""
	if m.searchHome && m.filterLocalLibrary(query, origin) {
		m.busy, m.status = true, "Saved matches found · checking Spotify catalog…"
		return m.catalogCommand(query, 0, m.viewGen, origin)
	}
	m.busy, m.status = true, "Checking saved music…"
	return m.search(query, m.viewGen, origin)
}

// filterLocalLibrary commits a saved-library filter only when something matches.
// A miss leaves the original browser intact while cached tracks are searched.
func (m *model) filterLocalLibrary(query string, origin *pageLocation) bool {
	var counts [3]int
	for column := range counts {
		counts[column] = len(m.homeRowsFor(column, query))
	}
	if counts[0]+counts[1]+counts[2] == 0 {
		return false
	}
	m.rememberPage(pageLibrary, query, origin)
	m.homeQuery, m.selected = query, 0
	m.busy, m.status = false, ""
	return true
}

// receiveLocalSearch owns the transition from a completed local query to its
// result page or catalog fallback. Obsolete reads cannot advance either route.
func (m *model) receiveLocalSearch(v loaded) tea.Cmd {
	if v.gen != m.viewGen {
		return nil
	}
	if m.pendingNavigationGen == v.gen {
		m.pendingNavigationGen = 0
	}
	m.busy = false
	if v.origin != nil && (v.origin.account != m.playback.Account || v.origin.account != m.service.Snapshot().Account) {
		m.status = ""
		return nil
	}
	if v.err != nil {
		message := v.err.Error()
		if errors.Is(v.err, music.ErrLibraryAuthorizationRequired) {
			message = libraryAuthorizationRequiredMessage
		}
		m.commandError, m.status = message, message
		return nil
	}
	m.commandError = ""
	if len(v.tracks) == 0 {
		return m.searchCatalogFallback(v.query, v.gen, v.origin)
	}
	m.rememberPage(pageSavedSearch, v.query, v.origin)
	m.searchQuery, m.results, m.page, m.selected = v.query, v.tracks, pageSavedSearch, 0
	m.status = fmt.Sprintf("%d saved matches · checking Spotify catalog…", len(m.results))
	return m.catalogCommand(v.query, 0, v.gen, v.origin)
}

// searchCatalogFallback is reached only by a current successful empty local
// search. It shares the existing bounded, account-scoped catalog request path.
func (m *model) searchCatalogFallback(query string, gen uint64, origin *pageLocation) tea.Cmd {
	m.pendingNavigationGen = gen
	m.busy, m.status = true, "No saved matches · checking Spotify catalog…"
	return m.catalogCommand(query, 0, gen, origin)
}
