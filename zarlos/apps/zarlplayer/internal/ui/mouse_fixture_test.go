package ui_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type mousePlay struct {
	kind music.Kind
	id   string
	opts music.PlayOptions
}

// mouseService uses the existing synchronized retrieval fixture for preview reads.
// Playback commands are executed synchronously by the public driver.
type mouseService struct {
	retrievalUIService
	plays  []mousePlay
	tracks []music.Track
}

func (s *mouseService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION && id == "search" {
		var tracks []music.Track
		query := strings.ToLower(q.Search)
		for _, track := range s.tracks {
			if strings.Contains(strings.ToLower(track.Title), query) || strings.Contains(strings.ToLower(track.Artist), query) || strings.Contains(strings.ToLower(track.Album), query) {
				tracks = append(tracks, track)
			}
		}
		return music.Result{Value: music.CollectionDetails{Tracks: tracks}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	return s.retrievalUIService.Get(ctx, kind, id, q)
}

func (s *mouseService) PlayEntity(_ context.Context, kind music.Kind, id string, opts music.PlayOptions) (music.Playback, error) {
	s.plays = append(s.plays, mousePlay{kind: kind, id: id, opts: opts})
	return s.playback, nil
}

func mouseFixture(t *testing.T, count, width, height int) (*driver, *mouseService) {
	t.Helper()
	s := &mouseService{}
	s.playback = music.Playback{Ready: true, Account: "mouse-account"}
	s.collections.ArtistState, s.collections.AlbumState = "ready", "ready"
	tracks := albumMigrationTracks(count)
	s.tracks = tracks
	s.playback.Queue = tracks
	catalog := music.CatalogPage{Complete: true, NextOffset: -1}
	for i := range count {
		playlist := music.Playlist{ID: fmt.Sprintf("spotify:playlist:mouse%02d", i), Name: fmt.Sprintf("Playlist %02d", i), Tracks: tracks}
		artist := music.SavedItem{ID: fmt.Sprintf("spotify:artist:mouse%02d", i), Name: fmt.Sprintf("Artist %02d", i)}
		album := music.SavedItem{ID: fmt.Sprintf("spotify:album:mouse%02d", i), Name: fmt.Sprintf("Album %02d", i), ArtistIDs: []string{"spotify:artist:mouse00"}}
		s.library = append(s.library, playlist)
		s.collections.Artists = append(s.collections.Artists, artist)
		s.collections.Albums = append(s.collections.Albums, album)
		s.set(music.ALBUM, album.ID, music.Result{Value: music.Album{ID: album.ID, Name: album.Name, Tracks: tracks}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}})
		catalog.Artists = append(catalog.Artists, music.CatalogItem{Ref: music.Ref{Kind: music.ARTIST, ID: artist.ID}, Name: artist.Name})
		catalog.Albums = append(catalog.Albums, music.CatalogItem{Ref: music.Ref{Kind: music.ALBUM, ID: album.ID}, Name: album.Name})
	}
	catalog.Tracks = tracks
	s.set(music.COLLECTION, music.CatalogSearchID, music.Result{Value: catalog, State: music.ReadState{State: music.Ready, Parts: music.Metadata}})
	d := retrievalSession(t, s)
	d.pulse()
	d.resize(width, height)
	return d, s
}

// mousePoint locates actual rendered text and converts its ANSI-free prefix to
// terminal cells, rather than assuming byte offsets or a fixed banner height.
func mousePoint(t *testing.T, d *driver, text string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(d.view(), "\n") {
		if x := strings.Index(line, text); x >= 0 {
			return ansi.StringWidth(line[:x]), y
		}
	}
	t.Fatalf("mouse target %q not rendered:\n%s", text, d.view())
	return 0, 0
}

func mouseClick(d *driver, x, y int) {
	d.t.Helper()
	d.run(d.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}))
}

func mouseClickText(t *testing.T, d *driver, text string) {
	t.Helper()
	x, y := mousePoint(t, d, text)
	mouseClick(d, x, y)
}

func mouseWheel(d *driver, x, y int, button tea.MouseButton) {
	d.t.Helper()
	d.run(d.send(tea.MouseWheelMsg{X: x, Y: y, Button: button}))
}

func mouseWheelText(t *testing.T, d *driver, text string, button tea.MouseButton) {
	t.Helper()
	x, y := mousePoint(t, d, text)
	mouseWheel(d, x, y, button)
}

func mouseFirst(t *testing.T, d *driver, prefix, want string) {
	t.Helper()
	for _, line := range strings.Split(d.view(), "\n") {
		if x := strings.Index(line, prefix); x >= 0 {
			if !strings.HasPrefix(line[x:], want) {
				t.Fatalf("first %q row is not %q:\n%s", prefix, want, d.view())
			}
			return
		}
	}
	t.Fatalf("no %q row:\n%s", prefix, d.view())
}

func mouseUnchanged(t *testing.T, d *driver, messages ...tea.Msg) {
	t.Helper()
	before := d.model.View().Content
	for _, msg := range messages {
		if cmd := d.send(msg); cmd != nil {
			t.Fatalf("ignored mouse event %T returned a command", msg)
		}
		if got := d.model.View().Content; got != before {
			t.Fatalf("ignored mouse event %T changed view:\n%s", msg, ansi.Strip(got))
		}
	}
}
