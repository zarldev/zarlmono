package ui

import (
	"fmt"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const previewRows = 6

type previewSelection struct {
	key, title, url string
	details         [5]string
	labels          [5]string
	durationMS      int64
}
type previewGeometry struct{ x, y, cols, rows, maxRows int }
type previewCacheEntry struct {
	art              artwork
	thumbnail        [5]string
	geometry         previewGeometry
	frame, placement string
	tooLarge         bool // oversized raw PNG cannot fit the encoded command budget
}

const (
	previewCacheEntries = 64
	previewCacheBytes   = 32 << 20
	previewCommandBytes = 48 << 20 // separate bound for encoded native frames
)

type previewState struct {
	loader                     *previewLoader
	key, url                   string
	generation                 uint64
	cachedURL                  string
	thumbnail                  [5]string
	failed, attempted, pending bool
	art                        artwork
	selected                   music.Result
	presented                  previewSelection
	selectedRef                music.Ref
	selectedAccount            string
	ArtworkPreviewCache
	hidden bool
}

func (m *model) selectedRef() (music.Ref, music.Query, bool) {
	if m.logs.active || m.splash || m.overlay != "" || m.selected < 0 {
		return music.Ref{}, music.Query{}, false
	}
	q := music.Query{Policy: music.PreferLocal, Parts: music.Metadata}
	visible := !m.preview.hidden && m.height >= 22 && m.width >= 30
	if visible {
		q.Parts |= music.ArtworkPart
	}
	var ref music.Ref
	switch m.page {
	case libraryPageName:
		rows := m.homeRows(m.homeColumn)
		if m.selected >= len(rows) || !visible {
			return ref, q, false
		}
		ref.ID = rows[m.selected].ID
		switch m.homeColumn {
		case 0:
			ref.Kind = music.PLAYLIST
		case 1:
			ref.Kind = music.ARTIST
		case 2:
			ref.Kind = music.ALBUM
		default:
			return ref, q, false
		}
	case artistPageName:
		rows := m.artistAlbums()
		if m.selected >= len(rows) || !visible && m.width < 70 {
			return ref, q, false
		}
		ref = music.Ref{Kind: music.ALBUM, ID: rows[m.selected].ID}
		if m.width >= 70 {
			q.Parts |= music.Tracks
		}
	case tracksPageName, pageSavedSearch, queuePageName:
		if !visible {
			return ref, q, false
		}
		var rows []music.Track
		switch m.page {
		case tracksPageName:
			rows = m.tracks
		case pageSavedSearch:
			rows = m.results
		default:
			rows = m.playback.Queue
		}
		if m.selected >= len(rows) {
			return ref, q, false
		}
		ref = music.Ref{Kind: music.TRACK, ID: rows[m.selected].URI}
	default:
		return ref, q, false
	}
	if ref.ID == "" {
		return ref, q, false
	}
	if !m.options.Demo && !strings.HasPrefix(ref.ID, "spotify:"+strings.ToLower(string(ref.Kind))+":") {
		return ref, q, false
	}
	return ref, q, true
}

func (m *model) selectedPreview() (previewSelection, bool) {
	if m.logs.active || m.preview.hidden || m.splash || m.overlay != "" || m.height < 22 || m.width < 30 || m.selected < 0 {
		return previewSelection{}, false
	}
	var s previewSelection
	switch m.page {
	case libraryPageName:
		rows := m.homeRows(m.homeColumn)
		if m.selected >= len(rows) {
			return s, false
		}
		item := rows[m.selected]
		s.key = fmt.Sprintf("home:%d:%s:%d", m.homeColumn, item.ID, m.selected)
		s.title, s.url = item.Name, item.ImageURL
		if m.homeColumn == 0 {
			s.details[0] = "playlist"
			for _, p := range m.library {
				if p.ID == item.ID {
					s.details[1] = playlistText(p.Description)
					if p.Cached || len(p.Tracks) > 0 {
						s.details[2] = fmt.Sprintf("%d tracks", len(p.Tracks))
					} else {
						s.details[2] = "saved playlist · track list not cached"
					}
					break
				}
			}
		} else {
			s.details[0] = item.Artist
			if m.homeColumn == 2 {
				s.details[2], s.details[3] = "label: —", "released: —"
			}
		}
	case artistPageName:
		rows := m.artistAlbums()
		if m.selected >= len(rows) {
			return s, false
		}
		item := rows[m.selected]
		s.key = fmt.Sprintf("artist:%s:%d", item.ID, m.selected)
		s.title, s.url, s.details[0] = item.Name, item.ImageURL, item.Artist
		s.details[2], s.details[3] = "label: —", "released: —"
	case tracksPageName, pageSavedSearch, queuePageName:
		var rows []music.Track
		switch m.page {
		case tracksPageName:
			rows = m.tracks
		case pageSavedSearch:
			rows = m.results
		default:
			rows = m.playback.Queue
		}
		if m.selected >= len(rows) {
			return s, false
		}
		t := rows[m.selected]
		s.key = fmt.Sprintf("%s:%d:%s", m.page, m.selected, t.URI)
		s.title, s.url = t.Title, t.ImageURL
		s.details[0], s.details[1] = "artist: "+t.Artist, "album: "+t.Album
		s.details[2], s.details[3] = labelLabel+previewKnown(t.Label), releasedLabel+previewKnown(t.Released)
		s.durationMS = t.DurationMS
	default:
		return s, false
	}
	ref, _, ok := m.selectedRef()
	if ok && m.preview.selectedRef == ref && m.preview.selectedAccount == m.playback.Account {
		switch v := m.preview.selected.Value.(type) {
		case music.Album:
			s.title = v.Name
			s.details[2], s.details[3] = labelLabel+previewKnown(v.Label), releasedLabel+previewKnown(v.Released)
			if v.ImageURL != "" {
				s.url = v.ImageURL
			}
			if m.albumPane.key.id == ref.ID {
				s.durationMS = m.albumPane.selectedDuration(ref.ID)
			}
		case music.TrackDetails:
			t := v.Track
			s.title = t.Title
			s.details[0], s.details[1] = "artist: "+t.Artist, "album: "+t.Album
			s.details[2], s.details[3] = labelLabel+previewKnown(t.Label), releasedLabel+previewKnown(t.Released)
			s.durationMS = t.DurationMS
			if t.ImageURL != "" {
				s.url = t.ImageURL
			}
		case music.ArtistDetails:
			s.title = v.Artist.Name
			if v.Artist.ImageURL != "" {
				s.url = v.Artist.ImageURL
			}
		case music.PlaylistDetails:
			s.title = v.Playlist.Name
			s.details[1] = playlistText(v.Playlist.Description)
			if v.Playlist.ImageURL != "" {
				s.url = v.Playlist.ImageURL
			}
		}
		if s.url == "" && m.preview.selected.Artwork != nil && m.preview.selected.Artwork.Asset != nil {
			s.url = m.preview.selected.Artwork.Asset.ID
		}
	}
	if m.options.Demo && s.url == "demo://cover" {
		s.url = "demo"
	}
	switch m.page {
	case tracksPageName, pageSavedSearch, queuePageName:
		s.labels = [5]string{"artist: ", "album: ", labelLabel, releasedLabel, addedLabel}
	case libraryPageName:
		if m.homeColumn != 0 {
			s.labels[1] = savedLabel
		}
	}
	return s, true
}

// presentedPreview keeps the last cover's entire metadata snapshot while a cold
// selection loads. Cursor/query selection remains immediate and independent.
// This is read-only: metadata and image commands are published in the same View.
func (m *model) presentedPreview() (previewSelection, bool) {
	s, ok := m.selectedPreview()
	if !ok {
		return s, false
	}
	artURL := m.previewArtworkURL(s)
	p := &m.preview
	if artURL != "" && artURL != s.url && p.presented.url == artURL && p.selectedAccount == m.playback.Account {
		return p.presented, true
	}
	return s, true
}

func (m *model) commitPreviewPresentation() {
	s, ok := m.presentedPreview()
	if ok {
		m.preview.presented = s
	}
}

func (m *model) previewTop() int { return m.height - 2 - previewRows }

func (m *model) listBottom() int {
	if m.interactionVisible() {
		return max(0, m.interactionTop()-1)
	}
	if _, ok := m.selectedPreview(); ok {
		return max(0, m.previewTop()-1) // leave the row above the preview for its divider
	}
	return m.height - 2
}

// togglePreview only changes the browsing preview; cached artwork and native pixels survive.
func (m *model) togglePreview(now time.Time) {
	p := &m.preview
	p.hidden = !p.hidden
	if p.loader != nil {
		p.loader.cancelActive()
	}
	p.key = "" // the query changes when artwork visibility changes
	p.attempted = false
	p.generation++
	m.previewTick(now)
}

// previewTick owns the one selected-entity Get and publishes its snapshot to both panes.
func (m *model) previewTick(now time.Time) {
	p := &m.preview
	defer m.commitPreviewPresentation()
	if p.selectedAccount != m.playback.Account {
		// Presentation pixels belong to an account, including cached row URLs.
		p.selected, p.selectedRef = music.Result{}, music.Ref{}
		p.presented = previewSelection{}
		p.selectedAccount = m.playback.Account
		p.cachedURL, p.art, p.thumbnail = "", artwork{}, [5]string{}
		p.Clear()
	}
	ref, q, valid := m.selectedRef()
	if p.loader != nil {
		for {
			select {
			case r := <-p.loader.results:
				if valid && r.gen == p.generation && r.ref == ref && r.query == q && r.account == m.playback.Account {
					p.selected, p.selectedRef, p.selectedAccount = r.entity, ref, r.account
					component := r.entity.Artwork
					if component == nil {
						if track, ok := r.entity.Value.(music.TrackDetails); ok {
							component = &track.Artwork
						}
					}
					p.pending = r.err == nil && r.entity.Updated != nil &&
						(r.entity.State.State == music.Pending || (component != nil && component.State == music.Pending))
					if r.art.url != "" && len(r.art.png) > 0 {
						if selected, shown := m.selectedPreview(); shown && selected.url != "" {
							r.art.url = selected.url
						}
						p.setArtwork(r.art, now)
						m.buildPreviewCommands(r.art.url)
					} else if !p.pending && r.query.Parts&music.ArtworkPart != 0 {
						// A terminal empty/error result must not retain the previous cover.
						p.remove(r.url)
						if selected, shown := m.selectedPreview(); shown {
							p.remove(selected.url)
						}
						p.cachedURL, p.art, p.thumbnail, p.failed = "", artwork{}, [5]string{}, true
					}
					m.albumPaneTick(now)
				}
			default:
				goto drained
			}
		}
	}
drained:
	if !valid {
		if p.key != "" {
			p.key = ""
			p.generation++
			p.attempted = false
			if p.loader != nil {
				p.loader.cancelActive()
			}
		}
		m.albumPaneTick(now)
		return
	}
	s, shown := m.selectedPreview()
	key := fmt.Sprintf("%s:%s:%s:%d", m.playback.Account, ref.Kind, ref.ID, q.Parts)
	if key != p.key {
		p.key, p.url = key, ""
		p.selected, p.selectedRef = music.Result{}, music.Ref{}
		p.attempted, p.pending, p.failed = false, true, false
		p.generation++
		if p.loader != nil {
			p.loader.cancelActive()
		}
		m.albumPaneTick(now)
	}
	if shown && (!p.failed || p.selectedRef != ref) {
		p.url = s.url
		if p.url != "" {
			if entry, hit := p.lookup(p.url, now); hit {
				p.use(entry)
				m.buildPreviewCommands(p.url)
			} else if m.imageURL == p.url && len(m.image.png) > 0 {
				a := m.image
				a.url = p.url
				p.setArtwork(a, now)
				m.buildPreviewCommands(p.url)
			}
		}
	}
	if !p.attempted && p.loader != nil {
		p.loader.submit(previewRequest{url: p.url, gen: p.generation, ref: ref, query: q, account: m.playback.Account})
		p.attempted = true
	}
}

func (p *previewState) lookup(url string, _ time.Time) (previewCacheEntry, bool) {
	return p.ArtworkPreviewCache.lookup(url)
}

func (p *previewState) use(entry previewCacheEntry) {
	p.cachedURL = entry.art.url
	p.art = entry.art
	p.thumbnail = entry.thumbnail
	p.failed = len(entry.art.png) == 0
}

func (p *previewState) setArtwork(a artwork, _ time.Time) {
	if a.url == "" {
		return
	}
	if len(a.png) == 0 {
		p.cachedURL, p.art, p.thumbnail, p.failed = a.url, a, [5]string{}, true
		return
	}
	p.ArtworkPreviewCache.Store(music.Artwork{ID: a.url, PNG: a.png, Width: a.width, Height: a.height, FallbackRows: a.fallbackRows, PreparedVersion: a.preparedVersion})
	entry := p.cache[a.url]
	p.use(entry)
}

// buildPreviewCommands runs only on ticks after new artwork or a geometry change.
func (m *model) buildPreviewCommands(url string) {
	if m.output != nil {
		m.preview.ArtworkPreviewCache.Prepare(url, m.previewTop())
	}
}

// previewRect fits artwork in ten cells by five rows without resampling the PNG.
func previewRect(width, height int) (int, int, int, int) {
	const maxRows = 5
	if width <= 0 || height <= 0 {
		return 0, 0, 0, 0
	}
	// A terminal cell is approximately twice as tall as it is wide.
	if width*maxRows*2 >= height*10 {
		cols := 10
		rows := max(1, min(maxRows, (height*10+width)/(width*2)))
		return (10 - cols) / 2, (maxRows - rows) / 2, cols, rows
	}
	rows := maxRows
	cols := max(1, min(10, (width*maxRows*2+height/2)/height))
	return (10 - cols) / 2, (maxRows - rows) / 2, cols, rows
}

// previewArtworkURL retains the last cover while the selected Get/component
// resolves. presentedPreview pairs that cover with its committed metadata.
func (m *model) previewArtworkURL(s previewSelection) string {
	p := &m.preview
	if p.selectedAccount != m.playback.Account {
		return ""
	}
	ref, _, valid := m.selectedRef()
	if valid && p.selectedRef == ref && p.failed && !p.pending {
		return ""
	}
	if entry, hit := p.cache[s.url]; hit && len(entry.art.png) > 0 {
		return s.url
	}
	if valid && p.loader != nil && (p.selectedRef != ref || p.pending) && len(p.art.png) > 0 {
		return p.cachedURL
	}
	return s.url
}

func (m *model) previewCommands() (string, string) {
	s, ok := m.selectedPreview()
	if !ok || m.output == nil {
		return "", ""
	}
	return m.preview.ArtworkPreviewCache.Commands(m.previewArtworkURL(s), m.previewTop())
}

func (m *model) drawPreview(b uv.Screen) {
	s, ok := m.presentedPreview()
	if !ok {
		return
	}
	p := &m.preview
	artURL := m.previewArtworkURL(s)
	m.line(b, 0, m.previewTop()-1, m.width, strings.Repeat("─", m.width), m.palette.Border)
	thumb := "no art"
	var rows [5]string
	ready := false
	if artURL != "" {
		if entry, hit := p.cache[artURL]; hit && len(entry.art.png) > 0 {
			rows, ready = entry.thumbnail, true
		} else if p.cachedURL == artURL && !p.failed {
			rows, ready = p.thumbnail, true
		}
		if !ready && p.cachedURL != artURL {
			thumb = loadingState
		}
	}
	// Five fixed image rows and a separate clock row share the six-row strip.
	for i := range previewRows {
		y := m.previewTop() + i
		if i < len(rows) && m.output == nil {
			row := ""
			if artURL != "" && ready {
				row = rows[i]
			}
			if row != "" {
				uv.NewStyledString(ansi.Truncate(row, 10, "")).Draw(b, uv.Rect(0, y, 10, 1))
			} else if i == 2 {
				m.line(b, (10-len(thumb))/2, y, len(thumb), thumb, m.palette.Muted)
			}
		}
		if i == 5 && s.durationMS > 0 {
			label := clock(s.durationMS)
			m.line(b, (10-len(label))/2, y, len(label), label, m.palette.Secondary)
		}
		if i == 0 {
			m.boldLine(b, 12, y, m.width-12, s.title, m.palette.Fg)
		} else {
			m.previewLabeledDetailLine(b, 12, y, m.width-12, s.labels[i-1], s.details[i-1])
		}
	}
}

// The label is chosen from the selection's schema, not parsed from raw metadata.
func (m *model) previewLabeledDetailLine(b uv.Screen, x, y, w int, label, text string) {
	if label == "" || text == "" {
		m.line(b, x, y, w, text, m.palette.Fg)
		return
	}
	m.line(b, x, y, w, label, m.palette.Muted)
	value := strings.TrimPrefix(text, label)
	color := m.metadataValueColour(label)
	const valueOffset = len("released: ")
	m.line(b, x+valueOffset, y, w-valueOffset, value, color)
}
