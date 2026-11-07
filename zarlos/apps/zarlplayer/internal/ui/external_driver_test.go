package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type driverService struct {
	library     []music.Playlist
	collections music.Collections
	playback    music.Playback
	searches    []string
	opens       []string
	actions     []music.Action
}

func (f *driverService) Get(_ context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	state := music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}
	switch kind {
	case music.COLLECTION:
		if q.Search != "" {
			f.searches = append(f.searches, q.Search)
			return music.Result{Value: music.CollectionDetails{Tracks: []music.Track{{Title: "Found"}}}, State: state}, nil
		}
		return music.Result{Value: music.CollectionDetails{Playlists: f.library, Collections: f.collections}, State: state}, nil
	case music.PLAYLIST, music.ALBUM:
		f.opens = append(f.opens, id)
		for _, p := range f.library {
			if p.ID == id {
				if kind == music.ALBUM {
					return music.Result{Value: music.Album{ID: p.ID, Name: p.Name, Tracks: p.Tracks}, State: state}, nil
				}
				return music.Result{Value: music.PlaylistDetails{Playlist: p}, State: state}, nil
			}
		}
		if kind == music.ALBUM {
			for _, album := range f.collections.Albums {
				if album.ID == id {
					return music.Result{Value: music.Album{ID: id, Name: album.Name}, State: state}, nil
				}
			}
		}
		return music.Result{Value: music.PlaylistDetails{Playlist: music.Playlist{ID: id}}, State: state}, nil
	case music.ARTIST:
		var albums []music.SavedItem
		for _, album := range f.collections.Albums {
			for _, artist := range album.ArtistIDs {
				if artist == id {
					albums = append(albums, album)
				}
			}
		}
		return music.Result{Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: id, Albums: albums, Complete: true, NextOffset: -1}}, State: state}, nil
	case music.TRACK:
		return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}}, State: state}, nil
	default:
		return music.Result{}, music.ErrUnsupported
	}
}
func (f *driverService) PlayEntity(context.Context, music.Kind, string, music.PlayOptions) (music.Playback, error) {
	return f.playback, nil
}
func (f *driverService) Action(_ context.Context, action music.Action) error {
	f.actions = append(f.actions, action)
	return nil
}
func (f *driverService) Snapshot() music.Playback                                    { return f.playback }
func (f *driverService) Connect(context.Context, string, func(music.AuthCode)) error { return nil }

type driver struct {
	t       *testing.T
	model   tea.Model
	service *driverService
}

func newDriver(t *testing.T, service *driverService, options ui.Options) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	options.DataDir = t.TempDir()
	d := &driver{t: t, model: ui.NewModel(t.Context(), service, options), service: service}
	// Init's first command is the provider load. Timer and startup-selection
	// commands are deliberately not run by this synchronous bounded harness.
	init := d.model.Init()
	if init == nil {
		t.Fatal("missing startup command")
	}
	batch, ok := init().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	// Observe already-active playback through a real timer update. Static
	// disconnected layout fixtures need no timer or background event loop.
	if service.playback.Ready || service.playback.Track.URI != "" || len(service.playback.Queue) != 0 {
		d.pulse()
	}
	return d
}
func (d *driver) send(msg tea.Msg) tea.Cmd {
	d.t.Helper()
	var cmd tea.Cmd
	d.model, cmd = d.model.Update(msg)
	return cmd
}
func (d *driver) run(cmd tea.Cmd) {
	d.t.Helper()
	for i := 0; cmd != nil && i < 8; i++ {
		message := cmd()
		if _, ok := message.(tea.BatchMsg); ok {
			d.t.Fatal("unexpected batch from user action")
		}
		cmd = d.send(message)
	}
	if cmd != nil {
		d.t.Fatal("command queue exceeded bound")
	}
}

// pulse advances one fresh, bounded timer tick without starting its replacement.
func (d *driver) pulse() {
	d.t.Helper()
	batch, ok := d.model.Init()().(tea.BatchMsg)
	if !ok || len(batch) < 3 {
		d.t.Fatal("missing bounded timer")
	}
	d.send(batch[2]())
}
func (d *driver) key(name string) {
	d.t.Helper()
	msg := tea.KeyPressMsg{Text: name}
	switch name {
	case "enter":
		msg = tea.KeyPressMsg{Code: uv.KeyEnter}
	case "esc":
		msg = tea.KeyPressMsg{Code: uv.KeyEsc}
	case "backspace":
		msg = tea.KeyPressMsg{Code: uv.KeyBackspace}
	case "down":
		msg = tea.KeyPressMsg{Code: uv.KeyDown}
	case "up":
		msg = tea.KeyPressMsg{Code: uv.KeyUp}
	case "left":
		msg = tea.KeyPressMsg{Code: uv.KeyLeft}
	case "right":
		msg = tea.KeyPressMsg{Code: uv.KeyRight}
	case "tab":
		msg = tea.KeyPressMsg{Code: uv.KeyTab}
	}
	d.run(d.send(msg))
}
func (d *driver) view() string    { return ansi.Strip(d.model.View().Content) }
func (d *driver) resize(w, h int) { d.send(tea.WindowSizeMsg{Width: w, Height: h}) }
func (d *driver) has(parts ...string) {
	d.t.Helper()
	view := d.view()
	for _, part := range parts {
		if !strings.Contains(view, part) {
			d.t.Fatalf("view missing %q:\n%s", part, view)
		}
	}
}
