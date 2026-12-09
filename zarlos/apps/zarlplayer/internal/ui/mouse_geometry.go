package ui

type browserColumn struct{ x, w int }

// browserColumns shares remainder distribution and separator gaps with drawing.
func browserColumns(width int) [3]browserColumn {
	var columns [3]browserColumn
	base, remainder, x := (width-2)/3, (width-2)%3, 0
	for i := range columns {
		w := base
		if i < remainder {
			w++
		}
		columns[i] = browserColumn{x, w}
		x += w + 1
	}
	return columns
}

func artistColumns(width int) (int, int, int) {
	if width < 70 {
		return width, 0, 0
	}
	left := width * 40 / 100
	return left, left + 3, width - left - 3
}

type browserPane struct {
	slot, x, y, w, h, heading int
	total, selected           int
}

func (p browserPane) contains(x, y int) bool {
	return x >= p.x && x < p.x+p.w && y >= p.y && y < p.y+p.h
}

func (m *model) browserPanes() []browserPane {
	y := m.browserContentY()
	if y >= m.listBottom() {
		return nil
	}
	switch m.page {
	case pageLibrary, catalogSearchPage:
		return m.columnBrowserPanes(y)
	case pageArtist:
		return m.artistBrowserPanes(y)
	case pageTracks, pageSavedSearch, pageQueue:
		if m.page == pageTracks && m.playlist != "" {
			y++
		}
		return []browserPane{{slot: 0, y: y + 1, w: m.width, h: max(0, m.listBottom()-y-1), heading: -1, total: m.count(), selected: m.selected}}
	case pageHelp:
		return []browserPane{{slot: 0, y: y, w: m.width, h: max(0, m.height-y-2), heading: -1, total: len(helpEntries()), selected: m.selected}}
	default:
		return nil
	}
}

func (m *model) columnBrowserPanes(y int) []browserPane {
	if m.page == catalogSearchPage && m.catalog.account != m.playback.Account {
		return nil
	}
	panes := make([]browserPane, 0, 3)
	for slot, col := range browserColumns(m.width) {
		var total int
		if m.page == pageLibrary {
			total = len(m.homeRows(slot))
		} else {
			total = m.catalogCountAt(slot)
		}
		selected := 0
		if m.browserPaneFocused(slot) {
			selected = m.selected
		}
		panes = append(panes, browserPane{slot, col.x, y + 1, col.w, max(0, m.listBottom()-y-1), y, total, selected})
	}
	return panes
}

func (m *model) artistBrowserPanes(y int) []browserPane {
	if y+1 >= m.listBottom() {
		return nil // the artist title fits, but neither column heading is painted
	}
	left, rightX, rightW := artistColumns(m.width)
	rows := m.artistAlbums()
	listY := y + 2 + len(m.artistListNotice(left, len(rows)))
	panes := []browserPane{{0, 0, listY, left, max(0, m.listBottom()-listY), y + 1, len(rows), m.selected}}
	if rightW > 0 {
		tracks := m.albumSongs()
		layout := m.albumSongLayout(y, len(tracks))
		panes = append(panes, browserPane{1, rightX, layout.y, rightW, layout.shown, y + 1, len(tracks), m.albumPane.song})
	}
	return panes
}
