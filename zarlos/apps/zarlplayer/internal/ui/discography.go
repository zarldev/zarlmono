package ui

import (
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type discographyLoaded struct {
	artistID       string
	account        string
	gen            uint64
	albums         []music.SavedItem
	requestStatus  music.RequestStatus
	err            error
	poll           bool
	paged          bool
	page           music.AlbumPage
	layer          music.Layer
	localExpansion bool
	force          bool
}

func (m *model) loadArtistAlbums() tea.Cmd {
	m.artistViewGen++
	m.artistPaging = true
	m.requestStatus = music.RequestStatus{}
	m.artistCatalogLoaded = false
	m.artistDiscography = nil
	m.artistDiscographyState = loadingState
	m.selected = 0
	m.artistNextOffset = 0
	m.artistPageComplete = false
	m.artistPagePending = true
	m.artistPageError = false
	m.artistNavCount = 0
	m.artistPageNavBaseline = 0
	m.artistLocalPages = 0
	m.artistLocalMiss = false
	m.artistPollPending = false
	m.artistRefreshPending = false
	m.artistLastPoll = time.Now()
	return m.artistAlbumCommand(m.artistViewGen, m.artistID, 0, false, false, false)
}
func (m *model) refreshArtistAlbums() tea.Cmd {
	m.artistViewGen++
	m.artistLastPoll = time.Now()
	m.artistLocalPages = 0
	m.artistLocalMiss = false
	m.artistRefreshPending = true
	m.artistPagePending = true
	m.artistPageError = false
	if !m.artistCatalogLoaded {
		m.artistDiscographyState = loadingState
	}
	return m.artistAlbumCommand(m.artistViewGen, m.artistID, 0, true, false, false)
}
func (m *model) nextArtistPage() tea.Cmd {
	return m.nextArtistPageAt(m.selected)
}

func (m *model) nextArtistPageAt(index int) tea.Cmd {
	if m.overlay != "" || m.splash || !m.artistCatalogLoaded || m.artistPageComplete || m.artistNextOffset < 0 || m.artistPagePending || m.artistRefreshPending || m.artistNavCount == m.artistPageNavBaseline || index < len(m.artistDiscography)-3 {
		return nil
	}
	m.artistPagePending = true
	return m.artistAlbumCommand(m.artistViewGen, m.artistID, m.artistNextOffset, false, m.artistPageError && !m.artistLocalMiss, false)
}
func (m *model) artistAlbumCommand(gen uint64, id string, offset int, force, poll bool, expansion ...bool) tea.Cmd {
	localExpansion := len(expansion) != 0 && expansion[0]
	ctx := m.ctx
	account := m.service.Snapshot().Account
	return func() tea.Msg {
		policy := music.PreferLocal
		if force {
			policy = music.Revalidate
		} else if poll {
			policy = music.LocalOnly
		}
		r, err := m.service.Get(ctx, music.ARTIST, id, music.Query{Parts: music.Metadata | music.ArtistAlbumsPart, Offset: offset, Policy: policy})
		v := discographyLoaded{artistID: id, account: account, gen: gen, paged: true, err: err, force: force, poll: poll, layer: r.State.Layer, localExpansion: localExpansion}
		if a, ok := r.Value.(music.ArtistDetails); ok {
			v.page = a.Albums
		} else if err == nil {
			v.err = music.ErrUnsupported
		}
		if p := r.State.RefreshProblem; p != nil {
			v.requestStatus = requestStatusFromProblem(p, "artist albums")
			if v.err == nil {
				v.err = music.ProblemError{Problem: *p}
			}
		}
		return v
	}
}

func discographyWarning(err error) string {
	var status interface{ HTTPStatusCode() int }
	if errors.As(err, &status) && status.HTTPStatusCode() != 0 {
		return fmt.Sprintf("HTTP %d; retry later", status.HTTPStatusCode())
	}
	return "artist albums unavailable"
}

func (m *model) receiveDiscography(v discographyLoaded) tea.Cmd {
	if m.page != pageArtist || v.artistID != m.artistID || v.gen != m.artistViewGen || v.account != m.service.Snapshot().Account {
		return nil
	}
	if !v.localExpansion || v.requestStatus.HTTPStatus != 0 {
		m.requestStatus = v.requestStatus
	}
	if v.paged {
		return m.receiveArtistPage(v)
	}
	if !v.poll {
		m.artistRefreshPending = false
	}
	selectedID := ""
	if m.selected >= 0 && m.selected < len(m.artistDiscography) && m.artistCatalogLoaded {
		selectedID = m.artistSelectionID()
	}
	if v.albums != nil {
		m.artistDiscography = append(make([]music.SavedItem, 0, len(v.albums)), v.albums...)
		m.artistCatalogLoaded = true
	}
	switch {
	case v.err != nil:
		if m.artistCatalogLoaded {
			m.artistDiscographyState = "cached · refresh unavailable: " + discographyWarning(v.err)
		} else {
			m.artistDiscographyState = "full discography unavailable: " + discographyWarning(v.err)
			if errors.Is(v.err, music.ErrLibraryAuthorizationRequired) {
				m.artistDiscographyState = "full discography unavailable; authorize via m menu"
			}
		}
	case m.artistCatalogLoaded:
		m.artistDiscographyState = readyState
	case !v.poll:
		m.artistDiscographyState = "full discography unavailable"
	}
	m.keepArtistSelection(selectedID)
	return nil
}

func (m *model) receiveArtistPage(v discographyLoaded) tea.Cmd {
	m.artistPagePending = false
	if v.force {
		m.artistRefreshPending = false
	}
	// poll is reserved for a cache-only page probe (ordinary paged requests
	// are never polled). A miss must not consume or complete the HTTP cursor.
	if v.poll && v.page.Albums == nil {
		m.artistPageNavBaseline = m.artistNavCount
		if v.localExpansion {
			m.artistLocalMiss = true
		}
		if !v.localExpansion {
			m.artistDiscographyState = "cached · rate limited; remaining albums not cached"
		}
		return nil
	}
	if v.err != nil {
		m.artistPageError = true
		if m.artistCatalogLoaded {
			m.artistDiscographyState = "cached · refresh unavailable: " + discographyWarning(v.err)
		} else {
			m.artistDiscographyState = "full discography unavailable: " + discographyWarning(v.err)
			if errors.Is(v.err, music.ErrLibraryAuthorizationRequired) {
				m.artistDiscographyState = "full discography unavailable; authorize via m menu"
			}
		}
		if v.page.Albums == nil {
			return nil
		}
	}
	if (v.err != nil || v.poll) && v.page.ArtistURI != m.artistID {
		m.artistPageNavBaseline = m.artistNavCount
		return nil
	}
	if v.page.ArtistURI != "" && v.page.ArtistURI != m.artistID {
		m.artistPageError = true
		m.artistPageNavBaseline = m.artistNavCount
		return nil
	}
	if (v.force && v.page.Offset != 0) || (!v.force && v.page.Offset != m.artistNextOffset) {
		m.artistPageError = true
		m.artistPageNavBaseline = m.artistNavCount
		if v.poll {
			m.artistDiscographyState = "cached · rate limited; remaining albums not cached"
		}
		return nil
	}
	m.artistLocalMiss = false
	selectedID := ""
	if m.artistCatalogLoaded && m.selected >= 0 && m.selected < len(m.artistDiscography) {
		selectedID = m.artistSelectionID()
	}
	// A failed forced page-zero reload may add newly cached albums, but must
	// never replace the existing list or lose its later-page cursor.
	preserve := v.force && v.err != nil && m.artistCatalogLoaded
	if !preserve && (v.force || v.page.Offset == 0) {
		m.artistDiscography = make([]music.SavedItem, 0, len(v.page.Albums))
	} else if !m.artistCatalogLoaded {
		return nil
	}
	seen := make(map[string]bool, len(m.artistDiscography)+len(v.page.Albums))
	for _, album := range m.artistDiscography {
		seen[album.ID] = true
	}
	for _, album := range v.page.Albums {
		id := album.ID
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		m.artistDiscography = append(m.artistDiscography, album)
	}
	m.artistCatalogLoaded = true
	if !preserve {
		m.artistPageComplete = v.page.Complete
		m.artistNextOffset = v.page.NextOffset
		if !m.artistPageComplete && m.artistNextOffset <= v.page.Offset {
			m.artistPageError = true // Never retry a non-progressing cursor on each tick.
		}
	}
	m.artistPageNavBaseline = m.artistNavCount
	if v.err == nil && !m.artistPageError && (!v.localExpansion || m.requestStatus.HTTPStatus == 0) {
		m.artistDiscographyState = readyState
		if !m.artistPageComplete {
			m.artistDiscographyState = "more albums load as you browse"
		}
	}
	m.keepArtistSelection(selectedID)
	// Expand only pages whose provenance proves the initial Get used known local
	// data. Each continuation is another Get with LocalOnly; a miss leaves the
	// provider cursor intact for an explicit near-end browse request.
	if (v.layer == music.Memory || v.layer == music.Local) &&
		!m.artistPageComplete && m.artistNextOffset > v.page.Offset &&
		m.artistNextOffset >= 0 &&
		m.artistLocalPages < 100 && len(m.artistDiscography) < 1000 {
		m.artistLocalPages++
		m.artistPagePending = true
		return m.artistAlbumCommand(m.artistViewGen, m.artistID, m.artistNextOffset, false, true, true)
	}
	return nil
}
