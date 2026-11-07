package ui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const historyLimit = 32

// pageLocation contains browsing data only. It never owns workers, images or playback.
type pageLocation struct {
	account, page, overlay, playlist, playlistID, searchQuery                               string
	selected, homeColumn                                                                    int
	homeQuery, homeSelectedID                                                               string
	homeSort                                                                                [2]browseSort
	tracks, results                                                                         []music.Track
	artistID, artistName, artistDiscographyState                                            string
	artistDiscography                                                                       []music.SavedItem
	artistSort                                                                              browseSort
	artistCatalogLoaded, artistPaging, artistPageComplete, artistPageError, artistLocalMiss bool
	artistNextOffset, artistLocalPages                                                      int
	artistNavCount, artistPageNavBaseline                                                   uint64
	artistPending                                                                           bool
	artistRefreshing                                                                        bool
	albumPane                                                                               albumPaneState
	requestStatus                                                                           music.RequestStatus
	refreshError, status                                                                    string
	watch                                                                                   refreshIntent
	currentContext                                                                          bool
	catalog                                                                                 catalogSearchState
}

func cloneSavedItems(items []music.SavedItem) []music.SavedItem {
	if items == nil {
		return nil
	}
	out := append([]music.SavedItem(nil), items...)
	for i := range out {
		out[i].ArtistIDs = append([]string(nil), items[i].ArtistIDs...)
	}
	return out
}

func (m *model) capturePage() *pageLocation {
	p := &pageLocation{
		account: m.playback.Account, page: m.page, overlay: m.overlay,
		currentContext: m.currentContext,
		selected:       m.selected, homeColumn: m.homeColumn, homeQuery: m.homeQuery,
		homeSelectedID: m.selectedHomeID(), homeSort: m.homeSort,
		playlist: m.playlist, playlistID: m.playlistID, searchQuery: m.searchQuery,
		tracks: music.CloneTracks(m.tracks), results: music.CloneTracks(m.results),
		artistID: m.artistID, artistName: m.artistName,
		artistDiscographyState: m.artistDiscographyState, artistDiscography: cloneSavedItems(m.artistDiscography),
		artistSort: m.artistSort, artistCatalogLoaded: m.artistCatalogLoaded,
		artistPaging: m.artistPaging, artistPageComplete: m.artistPageComplete,
		artistNextOffset: m.artistNextOffset, artistPageError: m.artistPageError,
		artistLocalMiss: m.artistLocalMiss, artistLocalPages: m.artistLocalPages,
		artistNavCount: m.artistNavCount, artistPageNavBaseline: m.artistPageNavBaseline,
		artistPending:    m.artistPagePending || m.artistRefreshPending,
		artistRefreshing: m.artistRefreshPending,
		albumPane:        m.albumPane, requestStatus: m.requestStatus,
		refreshError: m.refreshError, status: m.status, watch: m.watch,
		catalog: m.catalog,
	}
	p.catalog.page = music.CloneCatalogPage(m.catalog.page)
	p.albumPane.playlist.Tracks = music.CloneTracks(m.albumPane.playlist.Tracks)
	return p
}

func (m *model) clearHistory() {
	for i := range m.history {
		m.history[i] = nil
	}
	m.history = nil
	m.historyAlbumCursor = nil
}

// rememberPage records only actual route transitions and never records another account.
func (m *model) rememberPage(targetPage, targetID string, origin *pageLocation) {
	if origin == nil || origin.account != m.playback.Account {
		return
	}
	if m.historyAccount != origin.account {
		m.clearHistory()
		m.historyAccount = origin.account
	}
	if origin.overlay != overlayArt && origin.page == targetPage {
		switch targetPage {
		case pageTracks:
			if origin.playlistID == targetID && (targetID != "" || origin.currentContext) {
				return
			}
		case pageArtist:
			if origin.artistID == targetID {
				return
			}
		case pageSavedSearch:
			if origin.searchQuery == targetID {
				return
			}
		case catalogSearchPage:
			if origin.catalog.query == targetID {
				return
			}
		default:
			return
		}
	}
	if len(m.history) == historyLimit {
		m.history[0] = nil
		copy(m.history, m.history[1:])
		m.history[len(m.history)-1] = nil
		m.history = m.history[:len(m.history)-1]
	}
	m.history = append(m.history, origin)
}

func (m *model) previousPage() (tea.Cmd, bool) {
	if len(m.history) == 0 && m.pendingNavigationGen != 0 && m.pendingNavigationGen == m.viewGen {
		m.viewGen++ // Back can cancel a not-yet-visible destination at the root.
		m.cancelCatalogSearch()
		m.pendingNavigationGen, m.busy = 0, false
	}
	if len(m.history) != 0 {
		i := len(m.history) - 1
		p := m.history[i]
		m.history[i] = nil
		m.history = m.history[:i]
		if p.account != m.playback.Account {
			m.clearHistory()
			return nil, false
		}
		m.viewGen++
		m.cancelCatalogSearch()
		m.pendingNavigationGen = 0
		m.artistViewGen++
		m.pollPending, m.artistPollPending, m.artistRefreshPending = false, false, false
		m.busy = false
		m.page, m.overlay = p.page, p.overlay
		m.interactionReturnOverlay = ""
		m.selected, m.homeColumn, m.homeQuery, m.homeSort = p.selected, p.homeColumn, p.homeQuery, p.homeSort
		m.playlist, m.playlistID, m.searchQuery = p.playlist, p.playlistID, p.searchQuery
		m.currentContext = p.currentContext
		m.catalog = p.catalog
		m.catalog.page = music.CloneCatalogPage(p.catalog.page)
		m.catalog.pending = false
		m.catalog.gen = m.viewGen
		m.tracks, m.results = p.tracks, p.results
		m.artistID, m.artistName = p.artistID, p.artistName
		m.artistDiscography, m.artistDiscographyState = p.artistDiscography, p.artistDiscographyState
		m.artistSort, m.artistCatalogLoaded = p.artistSort, p.artistCatalogLoaded
		m.artistPaging, m.artistPageComplete, m.artistPageError = p.artistPaging, p.artistPageComplete, p.artistPageError
		m.artistNextOffset, m.artistLocalPages, m.artistLocalMiss = p.artistNextOffset, p.artistLocalPages, p.artistLocalMiss
		m.artistNavCount, m.artistPageNavBaseline = p.artistNavCount, p.artistPageNavBaseline
		m.artistPagePending = false
		m.albumPane = p.albumPane
		m.albumPane.key.artistGen = m.artistViewGen
		m.requestStatus, m.refreshError, m.status = p.requestStatus, p.refreshError, p.status
		m.commandError = ""
		m.clamp()
		if m.page == pageLibrary {
			m.keepHomeID(p.homeSelectedID)
		}
		m.historyAlbumCursor = nil
		if m.page == pageArtist && p.albumPane.focused {
			cursor := m.albumPane
			m.historyAlbumCursor = &cursor
		}
		m.preview.key = ""
		m.preview.selectedRef = music.Ref{}
		m.preview.selected = music.Result{}
		m.preview.selectedAccount = m.playback.Account
		m.preview.attempted, m.preview.pending, m.preview.failed = false, true, false
		m.preview.generation++
		if m.preview.loader != nil {
			m.preview.loader.cancelActive()
		}
		m.watch = refreshIntent{}
		m.updates.replace(refreshIntent{})
		if p.watch.channel != nil && (p.page == pageLibrary || p.page == pageTracks && p.watch.id == p.playlistID) {
			m.watchRetrieval(refreshIntent{kind: p.watch.kind, id: p.watch.id, gen: m.viewGen}, p.watch.channel)
		}
		if m.page == pageArtist && p.artistPending {
			m.artistPagePending, m.artistRefreshPending = true, p.artistRefreshing
			offset := p.artistNextOffset
			if !p.artistCatalogLoaded || p.artistRefreshing || offset < 0 {
				offset = 0
			}
			resume := m.artistAlbumCommand(m.artistViewGen, m.artistID, offset, false, false)
			if p.artistRefreshing {
				return func() tea.Msg {
					// Admit page zero as the previously requested refresh, but
					// keep the lookup cache-first instead of forcing new I/O.
					raw := resume()
					result, ok := raw.(discographyLoaded)
					if !ok {
						return raw
					}
					result.force = true
					return result
				}, true
			}
			return resume, true
		}
		return nil, true
	}
	return nil, false
}

func (m *model) restoreHistoryAlbumCursor() {
	cursor := m.historyAlbumCursor
	if cursor == nil || cursor.key != m.albumPane.key {
		return
	}
	if tracks := m.albumSongs(); len(tracks) > 0 {
		m.albumPane.focused = cursor.focused
		m.albumPane.song = min(max(0, cursor.song), len(tracks)-1)
		m.historyAlbumCursor = nil
	}
}

func (m *model) checkHistoryAccount() {
	account := m.playback.Account
	if m.historyAccount != account {
		m.cancelCatalogSearch()
		m.catalog = catalogSearchState{}
		if m.page == catalogSearchPage {
			m.viewGen++
			m.page = pageLibrary
			m.selected = 0
		}
		m.clearHistory()
		m.historyAccount = account
	}
}
