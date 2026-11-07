package ui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	catalogSearchPage    = "Catalog Search"
	overlayCatalogSearch = "catalog-search"
)

type catalogSearchState struct {
	query       string
	page        music.CatalogPage
	column      int
	pending     bool
	pagingError bool
	pageArmed   bool
	gen         uint64
	account     string
}

type catalogSearchResult struct {
	page    music.CatalogPage
	problem *music.Problem
	query   string
	offset  int
	gen     uint64
	request uint64
	account string
	origin  *pageLocation
	err     error
}

func (m *model) cancelCatalogSearch() {
	if m.catalogCancel != nil {
		m.catalogCancel()
		m.catalogCancel = nil
	}
	m.catalogRequest++
	m.catalog.pending = false
}

func (m *model) openCatalogSearch(from string) {
	m.interactionReturnOverlay = from
	m.overlay = overlayCatalogSearch
	m.resetInteractionScroll()
	m.input = m.catalog.query
}

func (m *model) catalogCommand(query string, offset int, gen uint64, origin *pageLocation) tea.Cmd {
	m.cancelCatalogSearch()
	ctx, cancel := context.WithCancel(m.ctx)
	m.catalogCancel = cancel
	m.catalog.pending = true
	account := m.service.Snapshot().Account
	request := m.catalogRequest
	return func() tea.Msg {
		if err := ctx.Err(); err != nil {
			return catalogSearchResult{query: query, offset: offset, gen: gen, account: account, origin: origin, request: request, err: err}
		}
		r, err := m.service.Get(ctx, music.COLLECTION, music.CatalogSearchID, music.Query{Search: query, Offset: offset, Parts: music.Metadata, Policy: music.PreferLocal})
		v := catalogSearchResult{query: query, offset: offset, gen: gen, account: account, origin: origin, err: err, request: request}
		if err == nil {
			var ok bool
			v.page, ok = r.Value.(music.CatalogPage)
			if !ok {
				v.err = music.ErrUnsupported
			} else if r.State.RefreshProblem != nil {
				problem := *r.State.RefreshProblem
				v.problem = &problem
			}
		}
		return v
	}
}

func (m *model) receiveCatalog(v catalogSearchResult) {
	if v.request != m.catalogRequest || v.gen != m.viewGen || v.account != m.service.Snapshot().Account || v.account != m.playback.Account {
		return
	}
	if v.offset != 0 && (m.page != catalogSearchPage || m.catalog.query != v.query || m.catalog.page.NextOffset != v.offset) {
		return
	}
	if v.offset == 0 && m.pendingNavigationGen == v.gen {
		m.pendingNavigationGen = 0
	}
	m.catalog.pending = false
	m.catalog.pageArmed = false
	m.busy = false
	if v.err != nil {
		m.status = "catalog search unavailable; retry with /"
		if errors.Is(v.err, music.ErrLibraryAuthorizationRequired) {
			m.status = "saved library authorization required; use m → Authorize saved library"
		}
		m.catalog.pagingError = v.offset != 0
		if v.offset == 0 {
			m.commandError = m.status
		}
		return
	}
	if v.offset == 0 {
		m.rememberPage(catalogSearchPage, v.query, v.origin)
		m.catalog = catalogSearchState{query: v.query, gen: v.gen, account: v.account}
		m.page = catalogSearchPage
		m.selected = 0
		m.commandError = ""
	}
	m.catalog.page = appendCatalogUnique(m.catalog.page, music.CloneCatalogPage(v.page))
	m.catalog.pagingError = v.problem != nil
	if m.catalog.page.NextOffset <= v.offset || m.catalog.page.NextOffset > music.CatalogSearchMaxOffset {
		m.catalog.page.Complete = true
	}
	m.status = fmt.Sprintf("%d artists · %d albums · %d tracks · / search · Tab columns", len(m.catalog.page.Artists), len(m.catalog.page.Albums), len(m.catalog.page.Tracks))
	if v.problem != nil {
		m.status = "cached catalog results · refresh unavailable; use / to retry"
		if v.problem.HTTPStatus == 429 {
			m.status = "cached catalog results · rate limited (429); use / to retry"
		}
	}
}

// appendCatalogUnique preserves the first hit for each exact provider identity.
// Pagination advances using provider offsets, not the deduplicated hit count.
func appendCatalogUnique(dst, src music.CatalogPage) music.CatalogPage {
	artists := make(map[string]bool, len(dst.Artists)+len(src.Artists))
	for _, item := range dst.Artists {
		artists[item.Ref.ID] = true
	}
	for _, item := range src.Artists {
		if !artists[item.Ref.ID] {
			dst.Artists = append(dst.Artists, item)
			artists[item.Ref.ID] = true
		}
	}
	albums := make(map[string]bool, len(dst.Albums)+len(src.Albums))
	for _, item := range dst.Albums {
		albums[item.Ref.ID] = true
	}
	for _, item := range src.Albums {
		if !albums[item.Ref.ID] {
			dst.Albums = append(dst.Albums, item)
			albums[item.Ref.ID] = true
		}
	}
	tracks := make(map[string]bool, len(dst.Tracks)+len(src.Tracks))
	for _, track := range dst.Tracks {
		tracks[track.URI] = true
	}
	for _, track := range src.Tracks {
		if !tracks[track.URI] {
			dst.Tracks = append(dst.Tracks, track)
			tracks[track.URI] = true
		}
	}
	dst.NextOffset, dst.Complete = src.NextOffset, src.Complete
	return dst
}

func (m *model) nextCatalogPage() tea.Cmd {
	c := &m.catalog
	if m.page != catalogSearchPage || !c.pageArmed || c.pending || c.pagingError || c.page.Complete || c.page.NextOffset <= 0 || c.page.NextOffset > music.CatalogSearchMaxOffset || c.account != m.playback.Account || m.catalogCount() == 0 || m.selected < m.catalogCount()-3 {
		return nil
	}
	return m.catalogCommand(c.query, c.page.NextOffset, m.viewGen, nil)
}

func (m *model) catalogCount() int {
	switch m.catalog.column {
	case 0:
		return len(m.catalog.page.Artists)
	case 1:
		return len(m.catalog.page.Albums)
	default:
		return len(m.catalog.page.Tracks)
	}
}

func (m *model) activateCatalog() tea.Cmd {
	i := m.selected
	if i < 0 || i >= m.catalogCount() {
		return nil
	}
	if m.catalog.account != m.playback.Account {
		return nil
	}
	switch m.catalog.column {
	case 0:
		item := m.catalog.page.Artists[i]
		m.cancelCatalogSearch()
		return m.openArtist(music.Artist{URI: item.Ref.ID, Name: item.Name})
	case 1:
		item := m.catalog.page.Albums[i]
		origin := m.capturePage()
		m.busy = true
		m.cancelCatalogSearch()
		m.viewGen++
		return m.open(item.Ref.ID, false, openKind, m.viewGen, origin)
	default:
		return m.play(music.CloneTracks(m.catalog.page.Tracks), i)
	}
}

func (m *model) drawCatalogSearch(b uv.Screen, y int) {
	if m.width < 3 || y < 0 || y >= m.listBottom() {
		return
	}
	base := (m.width - 2) / 3
	remainder := (m.width - 2) % 3
	x := 0
	for col, title := range []string{savedArtistsKind, savedAlbumsKind, "tracks"} {
		w := base
		if col < remainder {
			w++
		}
		m.sectionHeading(b, x, y, w, title, col == m.catalog.column)
		var rows []string
		switch col {
		case 0:
			for _, item := range m.catalog.page.Artists {
				rows = append(rows, item.Name)
			}
		case 1:
			for _, item := range m.catalog.page.Albums {
				rows = append(rows, item.Name)
			}
		case 2:
			for _, track := range m.catalog.page.Tracks {
				rows = append(rows, track.Title)
			}
		}
		available := max(0, m.listBottom()-y-1)
		if len(rows) == 0 && available > 0 {
			text := "no results"
			if m.catalog.pending && m.catalog.query == "" {
				text = "searching…"
			}
			if m.catalog.query == "" && !m.catalog.pending {
				text = "press / to search"
			}
			m.line(b, x, y+1, w, text, m.palette.Muted)
		}
		start := 0
		if col == m.catalog.column && available > 0 {
			start = ViewportStart(len(rows), m.selected, available)
		}
		for i := start; i < len(rows) && i-start < available; i++ {
			selected := col == m.catalog.column && i == m.selected
			marker := m.chrome().Marker(selected, false)
			color, bold := m.rowStyle(selected, false)
			switch {
			case selected:
				m.selectionLine(b, x, y+1+i-start, w, marker+rows[i])
			case bold:
				m.boldLine(b, x, y+1+i-start, w, marker+rows[i], color)
			default:
				m.line(b, x, y+1+i-start, w, marker+rows[i], color)
			}
		}
		x += w
		if col < 2 {
			m.line(b, x, y, 1, "│", m.palette.Border)
			x++
		}
	}
}
