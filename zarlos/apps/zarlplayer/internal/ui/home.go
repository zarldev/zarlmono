package ui

import (
	"fmt"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const savedArtistsLabel = "artists"

// homeRows returns only membership in the requested saved collection. Cached
// contexts are not evidence that an album or track is a saved playlist.
func (m *model) homeRows(column int) []music.SavedItem {
	return m.homeRowsFor(column, m.homeQuery)
}

func (m *model) homeRowsFor(column int, query string) []music.SavedItem {
	var source []music.SavedItem
	switch column {
	case 0:
		for _, p := range m.library {
			id := strings.ToLower(p.ID)
			if strings.HasPrefix(id, "spotify:album:") || strings.HasPrefix(id, "spotify:track:") {
				continue
			}
			if strings.HasPrefix(id, "spotify:playlist:") {
				name := strings.TrimSpace(p.Name)
				if strings.EqualFold(name, p.ID) || strings.HasPrefix(strings.ToLower(name), "spotify:playlist:") {
					continue
				}
			}
			source = append(source, music.SavedItem{ID: p.ID, Name: playlistText(p.Name)})
		}
	case 1:
		source = m.collections.Artists
	case 2:
		source = m.collections.Albums
	default:
		return nil
	}
	query = strings.ToLower(query)
	rows := make([]music.SavedItem, 0, len(source))
	for _, item := range source {
		if query != "" && !strings.Contains(strings.ToLower(item.Name), query) && !strings.Contains(strings.ToLower(item.Artist), query) {
			continue
		}
		item.ArtistIDs = append([]string(nil), item.ArtistIDs...)
		rows = append(rows, item)
	}
	if column == 1 || column == 2 {
		return sortedItems(rows, m.homeSort[column-1])
	}
	return rows
}

func (m *model) moveHomeColumn(delta int) {
	m.homeColumn = ((m.homeColumn+delta)%3 + 3) % 3
	m.selected = 0
}

func (m *model) artistAlbums() []music.SavedItem {
	if m.artistID == "" {
		return nil
	}
	if m.artistCatalogLoaded {
		return sortedItems(m.artistDiscography, m.artistSort)
	}
	if m.artistDiscographyState == loadingState {
		return nil
	}
	// Only actual saved membership may be shown when the full catalogue is unavailable.
	var rows []music.SavedItem
	for _, album := range m.collections.Albums {
		for _, id := range album.ArtistIDs {
			if id == m.artistID {
				album.ArtistIDs = append([]string(nil), album.ArtistIDs...)
				rows = append(rows, album)
				break
			}
		}
	}
	return sortedItems(rows, m.artistSort)
}

// homeEmptyMessage never treats an unchecked collection as a confirmed empty one.
func (m *model) disconnectedHomeHint() string {
	if m.passwordlessSession() {
		if m.busy {
			return "restoring saved session…"
		}
		return "connect via m menu"
	}
	return "connect or unlock via m menu"
}

func (m *model) homeEmptyMessage(column int) string {
	kind := []string{playlistsLabel, savedArtistsLabel, savedAlbumsKind}[column]
	if column == 0 {
		if !m.playback.Ready {
			return m.disconnectedHomeHint()
		}
		if m.libraryStatus == "" {
			return loadingPlaylistsMessage
		}
		if m.homeQuery != "" && len(m.homeRows(0)) == 0 && len(m.library) > 0 && !strings.HasPrefix(strings.ToLower(m.libraryStatus), "error") {
			return "no matches"
		}
		if strings.Contains(strings.ToLower(m.libraryStatus), "no saved") || strings.Contains(strings.ToLower(m.libraryStatus), "empty") || strings.HasPrefix(m.libraryStatus, "0 saved") {
			return "no saved playlists"
		}
		if strings.Contains(m.libraryStatus, " saved playlists") {
			return loadingPlaylistsMessage
		}
		return m.libraryStatus
	}
	state := m.collections.ArtistState
	items := m.collections.Artists
	if column == 2 {
		state, items = m.collections.AlbumState, m.collections.Albums
	}
	switch strings.ToLower(state) {
	case readyState, "empty":
		if m.homeQuery != "" && len(items) > 0 {
			return "no matches"
		}
		return "no saved " + kind
	case "disconnected":
		return "disconnected"
	case "", loadingState:
		if !m.playback.Ready {
			return m.disconnectedHomeHint()
		}
		return "loading saved " + kind + "…"
	default:
		if httpFailureCode(state) == "403" {
			return "unavailable (HTTP 403)"
		}
		return state
	}
}

// drawHome owns only content above the status/footer rows.
func (m *model) drawHome(b uv.Screen, y int) {
	if m.width < 3 || y < 0 || y >= m.listBottom() {
		return
	}
	columns := browserColumns(m.width)
	for col, title := range []string{playlistsLabel, savedArtistsLabel, "albums"} {
		x, w := columns[col].x, columns[col].w
		m.sectionHeading(b, x, y, w, title, col == m.homeColumn)
		rows := m.homeRows(col)
		available := max(0, m.listBottom()-y-1)
		if len(rows) == 0 && available > 0 {
			message := m.homeEmptyMessage(col)
			var state string
			switch col {
			case 0:
				state = m.libraryStatus
			case 1:
				state = m.collections.ArtistState
			default:
				state = m.collections.AlbumState
			}
			m.line(b, x, y+1, w, message, m.metadataStateColour(state))
		}
		selected := 0
		if col == m.homeColumn {
			selected = m.selected
		}
		start := m.browserStart(col, len(rows), selected, available)
		for i := start; i < len(rows) && i-start < available; i++ {
			selected := col == m.homeColumn && i == m.selected
			marker := m.chrome().Marker(selected, false)
			color, bold := m.rowStyle(selected, false)
			switch {
			case selected:
				m.selectionLine(b, x, y+1+i-start, w, marker+rows[i].Name)
			case bold:
				m.boldLine(b, x, y+1+i-start, w, marker+rows[i].Name, color)
			default:
				m.line(b, x, y+1+i-start, w, marker+rows[i].Name, color)
			}
		}
		if col < 2 {
			m.line(b, x+w, y, 1, "│", m.palette.Border)
		}
	}
}

// wrapArtistStatus breaks at display-cell boundaries, not UTF-8 byte offsets.
func wrapArtistStatus(message string, width int) []string {
	return interactionLines(strings.Join(strings.Fields(message), " "), width)
}

// artistListNotice supplies the same status rows to painting and hit geometry.
func (m *model) artistListNotice(width, count int) []string {
	if m.artistDiscographyState != readyState {
		message := m.artistDiscographyState
		switch message {
		case "":
			message = "discography unavailable; authorize via m menu"
		case loadingState:
			message = "loading albums…"
		}
		if httpFailureCode(message) == "429" {
			message = "HTTP 429 · saved albums"
			if m.artistCatalogLoaded {
				message = "HTTP 429 · cached catalog"
			}
		}
		return wrapArtistStatus(message, width)
	}
	if m.artistCatalogLoaded && (!m.artistPaging || m.artistPageComplete) && count == 0 {
		return []string{"no albums returned for this artist"}
	}
	if m.artistPaging && m.artistCatalogLoaded && !m.artistPageComplete {
		return []string{"more albums load as you browse"}
	}
	return nil
}

func (m *model) drawArtist(b uv.Screen, y int) {
	bottom := m.listBottom()
	if y < 0 || y >= bottom {
		return
	}
	m.centeredLine(b, y, m.artistName, m.palette.Fg)

	rows := m.artistAlbums()
	left, rightX, rightW := artistColumns(m.width)
	if rightW > 0 {
		for row := y + 1; row < bottom; row++ {
			m.line(b, left+1, row, 1, "│", m.palette.Border)
		}
	}
	if y+1 < bottom {
		m.sectionHeading(b, 0, y+1, left, "albums", !m.albumPane.focused)
		if rightW > 0 {
			m.sectionHeading(b, rightX, y+1, rightW, "tracks", m.albumPane.focused)
		}
	}
	listY := y + 2
	colour := m.palette.Muted
	if m.artistDiscographyState != readyState {
		colour = m.metadataStateColour(m.artistDiscographyState)
	}
	for _, line := range m.artistListNotice(left, len(rows)) {
		if listY < bottom {
			m.line(b, 0, listY, left, line, colour)
		}
		listY++
	}
	available := max(0, bottom-listY)
	start := m.browserStart(0, len(rows), m.selected, available)
	for i := start; i < len(rows) && i-start < available; i++ {
		mark := "  "
		color, bold := m.rowStyle(i == m.selected, false)
		if i == m.selected {
			mark = m.chrome().Marker(true, false)
		}
		switch {
		case i == m.selected:
			m.selectionLine(b, 0, listY+i-start, left, mark+rows[i].Name)
		case bold:
			m.boldLine(b, 0, listY+i-start, left, mark+rows[i].Name, color)
		default:
			m.line(b, 0, listY+i-start, left, mark+rows[i].Name, color)
		}
	}
	m.drawArtistTracks(b, y, bottom, rightX, rightW, rows)
}

func (m *model) drawArtistTracks(b uv.Screen, y, bottom, rightX, rightW int, rows []music.SavedItem) {
	if rightW == 0 || y+2 >= bottom || m.selected < 0 || m.selected >= len(rows) {
		return
	}
	m.boldLine(b, rightX, y+2, rightW, rows[m.selected].Name, m.palette.Fg)
	paneY := y + 3
	s := &m.albumPane
	key := albumPaneKey{m.playback.Account, m.artistViewGen, rows[m.selected].ID}
	if s.key != key || !s.ready {
		if paneY < bottom {
			m.line(b, rightX, paneY, rightW, "loading tracks…", m.palette.Muted)
		}
		return
	}
	if paneY < bottom && (s.playlist.RefreshError != "" || (s.err != nil && len(s.playlist.Tracks) > 0) || s.playlist.Status == refreshingState) {
		status := "refreshing tracks…"
		if s.playlist.RefreshError != "" || s.err != nil {
			status = "cached · refresh unavailable"
		}
		m.line(b, rightX, paneY, rightW, status, m.metadataStateColour(status))
		paneY++
	}
	if s.state.State == music.Partial && s.state.Parts&music.Tracks == 0 {
		if paneY < bottom {
			m.line(b, rightX, paneY, rightW, "tracks not cached", m.palette.Muted)
		}
		return
	}
	if s.err != nil && len(s.playlist.Tracks) == 0 {
		if paneY < bottom {
			m.line(b, rightX, paneY, rightW, "tracks unavailable", m.palette.Error)
		}
		return
	}
	tracks := browsableTracks(s.playlist.Tracks)
	if len(tracks) == 0 && paneY < bottom {
		m.line(b, rightX, paneY, rightW, "no tracks returned", m.palette.Muted)
	}
	layout := m.albumSongLayout(y, len(tracks))
	shown := layout.shown
	start := m.browserStart(1, len(tracks), s.song, shown)
	for i := start; i < len(tracks) && i-start < shown; i++ {
		t := tracks[i]
		duration := ""
		if t.DurationMS > 0 {
			duration = clock(t.DurationMS)
		}
		selected := i == s.song
		playing := t.URI != "" && t.URI == m.playback.Track.URI
		color, bold := m.rowStyle(selected, playing)
		prefix := fmt.Sprintf("%s%*d ", m.rowMarker(selected, playing), len(strconv.Itoa(len(tracks))), i+1)
		nameW := max(0, rightW-ansi.StringWidth(prefix)-ansi.StringWidth(duration)-1)
		name := prefix + ansi.Truncate(tableText(t.Title), nameW, "")
		switch {
		case selected:
			if duration != "" {
				name += strings.Repeat(" ", max(0, rightW-ansi.StringWidth(name)-ansi.StringWidth(duration))) + duration
			}
			m.selectionLine(b, rightX, paneY+i-start, rightW, name)
		case bold:
			m.boldLine(b, rightX, paneY+i-start, rightW, name, color)
		default:
			m.line(b, rightX, paneY+i-start, rightW, name, color)
		}
		if duration != "" && !selected {
			durationColor := color
			if !playing {
				durationColor = m.palette.Secondary
			}
			m.line(b, rightX+rightW-ansi.StringWidth(duration), paneY+i-start, ansi.StringWidth(duration), duration, durationColor)
		}
	}
	if layout.footer {
		indicator := fmt.Sprintf("↓ %d more tracks", len(tracks)-start-shown)
		if start+shown == len(tracks) {
			indicator = fmt.Sprintf("↑ %d earlier tracks", start)
		}
		m.line(b, rightX, layout.y+shown, rightW, indicator, m.palette.Muted)
	}
}
