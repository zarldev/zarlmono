package ui_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// sortSafetyService supplies actual collection and paged Get results to a Session.
type sortSafetyService struct {
	driverService
	queries  []music.Query
	initial  music.Layer
	problem  *music.Problem
	failOpen bool
	tracks   []music.Track
	index    int
}

func (s *sortSafetyService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if s.failOpen && (kind == music.PLAYLIST || kind == music.ALBUM) {
		return music.Result{}, errors.New("fixture unavailable")
	}
	if kind != music.ARTIST || s.initial == "" {
		return s.driverService.Get(ctx, kind, id, q)
	}
	if q.Parts&music.ArtistAlbumsPart == 0 {
		return music.Result{Value: music.ArtistDetails{Artist: music.Artist{URI: id, Name: "Artist Fixture"}}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	s.queries = append(s.queries, q)
	if q.Offset == 30 && q.Policy == music.LocalOnly {
		return music.Result{}, errors.New("local cache miss")
	}
	p := music.AlbumPage{ArtistURI: id, Offset: q.Offset, NextOffset: q.Offset + 10}
	for i := range 10 {
		name := fmt.Sprintf("Z %02d", i)
		if q.Offset != 0 {
			name = fmt.Sprintf("A %02d", q.Offset+i)
		}
		p.Albums = append(p.Albums, music.SavedItem{ID: fmt.Sprintf("id-%d", q.Offset+i), Name: name})
	}
	layer := music.Local
	if q.Offset == 0 {
		layer = s.initial
	}
	state := music.ReadState{Layer: layer, State: music.Ready, Parts: q.Parts}
	if q.Offset == 0 {
		state.RefreshProblem = s.problem
	}
	return music.Result{Value: music.ArtistDetails{Albums: p}, State: state}, nil
}
func (s *sortSafetyService) PlayingContext() ([]music.Track, int) { return s.tracks, s.index }

func sortSafetyDriver(t *testing.T, s *sortSafetyService) *driver {
	d := remainingPagesDriver(t, s)
	d.resize(90, 60)
	return d
}

// sortSafetyPress returns the unexecuted command for testing asynchronous navigation.
func sortSafetyPress(d *driver, name string) tea.Cmd {
	msg := tea.KeyPressMsg{Text: name}
	switch name {
	case "enter":
		msg = tea.KeyPressMsg{Code: uv.KeyEnter}
	case "backspace":
		msg = tea.KeyPressMsg{Code: uv.KeyBackspace}
	}
	return d.send(msg)
}
func sortSafetyStep(d *driver, cmd tea.Cmd) tea.Cmd {
	d.t.Helper()
	if cmd == nil {
		d.t.Fatal("missing provider command")
	}
	return d.send(cmd())
}
func sortSafetyRow(view, name string) bool {
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, name) && strings.ContainsAny(line, "▸▶") {
			return true
		}
	}
	return false
}
func sortSafetyColumn(view string, column int) string {
	rows := strings.Split(view, "\n")
	for header, row := range rows {
		if !strings.Contains(row, "playlists") || !strings.Contains(row, "artists") || !strings.Contains(row, "albums") {
			continue
		}
		var separators []int
		for x, cell := range []rune(row) {
			if cell == '│' {
				separators = append(separators, x)
			}
		}
		if len(separators) != 2 {
			continue
		}
		bounds := []int{0, separators[0] + 1, separators[1] + 1, len([]rune(row))}
		var result []string
		for _, body := range rows[header+1:] {
			if strings.Contains(body, "────────") {
				break
			}
			cells := []rune(body)
			if len(cells) >= bounds[column+1] {
				result = append(result, string(cells[bounds[column]:bounds[column+1]]))
			}
		}
		return strings.Join(result, "\n")
	}
	var cells []string
	for _, row := range strings.Split(view, "\n") {
		if !strings.Contains(row, "│") {
			continue
		}
		parts := strings.Split(row, "│")
		if column < len(parts) {
			cells = append(cells, parts[column])
		}
	}
	if len(cells) == 0 {
		return view
	}
	return strings.Join(cells, "\n")
}

func sortSafetyOrder(view string, names ...string) bool {
	view = sortSafetyColumn(view, 0)
	previous := -1
	for _, name := range names {
		i := strings.Index(view, name)
		if i < 0 || i <= previous {
			return false
		}
		previous = i
	}
	return true
}
