package ui

import (
	"sort"
	"strings"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type browseSort uint8

const (
	sortAZ browseSort = iota
	sortZA
	sortOriginal
)

func sortedItems(items []music.SavedItem, order browseSort) []music.SavedItem {
	rows := make([]music.SavedItem, len(items))
	copy(rows, items)
	if order == sortOriginal {
		return rows
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := strings.ToLower(strings.TrimSpace(tableText(rows[i].Name))), strings.ToLower(strings.TrimSpace(tableText(rows[j].Name)))
		if a == b {
			return false
		}
		if order == sortZA {
			return a > b
		}
		return a < b
	})
	return rows
}

func (m *model) artistSelectionID() string {
	rows := m.artistAlbums()
	if m.selected >= 0 && m.selected < len(rows) {
		return rows[m.selected].ID
	}
	return ""
}
func (m *model) keepArtistSelection(id string) {
	if id != "" {
		for i, row := range m.artistAlbums() {
			if row.ID == id {
				m.selected = i
				return
			}
		}
	}
	m.clamp()
}

func (m *model) cycleBrowseSort() {
	var order *browseSort
	var id string
	switch {
	case m.page == pageLibrary && (m.homeColumn == 1 || m.homeColumn == 2):
		order = &m.homeSort[m.homeColumn-1]
		id = m.selectedHomeID()
	case m.page == pageArtist:
		order = &m.artistSort
		id = m.artistSelectionID()
	default:
		return
	}
	*order = (*order + 1) % 3
	if m.page == pageLibrary {
		m.keepHomeID(id)
	} else {
		m.keepArtistSelection(id)
	}
	m.status = []string{"sort: a–z", "sort: z–a", "sort: original order"}[*order]
	if m.page == pageArtist && m.artistPaging && !m.artistPageComplete {
		m.status += " · loaded albums only"
	}
}
