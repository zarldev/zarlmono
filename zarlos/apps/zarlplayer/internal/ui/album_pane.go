package ui

import (
	"math"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func albumViewSnapshot(r music.Result) (music.Playlist, music.ReadState, error) {
	a, ok := r.Value.(music.Album)
	if !ok {
		return music.Playlist{}, r.State, music.ErrUnsupported
	}
	p := music.Playlist{ID: a.ID, Name: a.Name, Label: a.Label, Released: a.Released, ImageURL: a.ImageURL, FetchedAt: r.State.VerifiedAt, NextCheck: r.State.NextCheck}
	if r.State.Parts&music.Tracks != 0 {
		p.Tracks = music.CloneTracks(a.Tracks)
	}
	if r.State.State == music.Pending {
		p.Status = refreshingState
	}
	if r.State.RefreshProblem != nil {
		p.RefreshError = r.State.RefreshProblem.Status
	}
	return p, r.State, nil
}

type albumPaneKey struct {
	account   string
	artistGen uint64
	id        string
}

type albumPaneState struct {
	key      albumPaneKey
	playlist music.Playlist
	err      error
	state    music.ReadState
	ready    bool
	focused  bool
	song     int // cursor in browsable tracks, independent of selected album
}

// albumSongLayout is shared by the pane renderer and focus/action guards.
// The last row is reserved for a footer only when at least one song still fits.
type albumSongLayout struct {
	y, shown int
	footer   bool
}

func (m *model) albumSongLayout(artistY, trackCount int) albumSongLayout {
	y := artistY + 3 // artist title, column headings, album heading
	if m.albumPane.playlist.RefreshError != "" || (m.albumPane.err != nil && len(m.albumPane.playlist.Tracks) > 0) || m.albumPane.playlist.Status == refreshingState {
		y++
	}
	space := max(0, m.listBottom()-y)
	shown := min(trackCount, space)
	footer := trackCount > space && space > 1
	if footer {
		shown--
	}
	return albumSongLayout{y: y, shown: shown, footer: footer}
}

// albumSongs only exposes the current album's loaded, selectable tracks.
func (m *model) albumSongs() []music.Track {
	s := &m.albumPane
	if m.page != artistPageName || m.overlay != "" || m.splash || m.logs.active || m.width < 70 || !s.ready || s.key.account != m.playback.Account || s.key.artistGen != m.artistViewGen || m.selected < 0 {
		return nil
	}
	rows := m.artistAlbums()
	if m.selected >= len(rows) || s.key.id == "" || rows[m.selected].ID != s.key.id ||
		m.preview.selectedRef != (music.Ref{Kind: music.ALBUM, ID: s.key.id}) || m.preview.selectedAccount != s.key.account ||
		s.state.Parts&music.Tracks == 0 || s.err != nil && len(s.playlist.Tracks) == 0 {
		return nil
	}
	tracks := browsableTracks(s.playlist.Tracks)
	if m.albumSongLayout(m.browserContentY(), len(tracks)).shown == 0 {
		return nil
	}
	return tracks
}

func (m *model) albumPaneTick(_ time.Time) {
	s := &m.albumPane
	var key albumPaneKey
	if m.page == artistPageName && m.overlay == "" && !m.splash && !m.logs.active && m.width >= 70 && m.selected >= 0 {
		rows := m.artistAlbums()
		if m.selected < len(rows) {
			key = albumPaneKey{m.playback.Account, m.artistViewGen, rows[m.selected].ID}
		}
	}
	if key != s.key {
		*s = albumPaneState{key: key}
	}
	if key.id == "" || m.preview.selectedRef != (music.Ref{Kind: music.ALBUM, ID: key.id}) || m.preview.selectedAccount != key.account {
		return
	}
	p, state, err := albumViewSnapshot(m.preview.selected)
	s.playlist, s.state, s.err, s.ready = p, state, err, true
	if tracks := m.albumSongs(); len(tracks) == 0 {
		s.focused, s.song = false, 0
	} else {
		s.song = max(0, min(s.song, len(tracks)-1))
		m.restoreHistoryAlbumCursor()
	}
}

// selectedDuration only reports a complete, current, positive-duration snapshot.
func (s *albumPaneState) selectedDuration(albumID string) int64 {
	if !s.ready || s.key.id != albumID || s.err != nil && len(s.playlist.Tracks) == 0 {
		return 0
	}
	var total int64
	if len(s.playlist.Tracks) == 0 {
		return 0
	}
	for _, t := range s.playlist.Tracks {
		if t.DurationMS <= 0 || total > math.MaxInt64-t.DurationMS {
			return 0
		}
		total += t.DurationMS
	}
	return total
}
