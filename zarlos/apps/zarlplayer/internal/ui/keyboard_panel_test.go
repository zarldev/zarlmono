package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func panelKey(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

type panelArtistService struct{ driverService }

func (s *panelArtistService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.TRACK {
		return music.Result{Value: music.TrackDetails{Artists: []music.Artist{{URI: "spotify:artist:aaaaaaaaaaaaaaaaaaaaaa", Name: "One"}, {URI: "spotify:artist:bbbbbbbbbbbbbbbbbbbbbb", Name: "Two"}}}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}

func panelDriver(t *testing.T) *driver {
	t.Helper()
	service := &driverService{library: []music.Playlist{{ID: "panel-tracks", Name: "Panel Tracks", Tracks: []music.Track{{Title: "first"}, {Title: "second"}}}}}
	d := newDriver(t, service, ui.Options{})
	d.resize(60, 24)
	d.key("enter")
	d.key("down")
	d.has("first", "second")
	return d
}

func TestKeyboardContextsAndPanelPaging(t *testing.T) {
	d := panelDriver(t)
	before := d.view()
	for _, k := range []string{"N", "E", "A"} {
		d.key(k)
		if d.view() != before || len(d.service.actions) != 0 {
			t.Fatalf("%s dispatched from browser", k)
		}
	}
	d.key("f")
	if len(d.service.actions) != 0 {
		t.Fatal("artwork dispatched player action")
	}
	d.key("esc")
	for _, opener := range []string{"h"} {
		d.key(opener)
		view := d.view()
		if !strings.Contains(strings.ToLower(view), "help") || !strings.Contains(view, "second") {
			t.Fatalf("%s did not open bottom help over tracks: %q", opener, view)
		}
		d.send(panelKey(uv.KeyPgDown))
		if len(d.service.actions) != 0 || !strings.Contains(d.view(), "second") {
			t.Fatal("paging help changed browser or dispatched action")
		}
		d.key("esc")
		d.has("first", "second")
	}
	d.key("s")
	for _, r := range "qQaENnpdfcvASR" {
		d.key(string(r))
	}
	d.send(panelKey(uv.KeyPgDown))
	d.has("qQaENnpdfcvASR", "second")
	if len(d.service.actions) != 0 {
		t.Fatalf("editor dispatched actions: %v", d.service.actions)
	}
	d.key("backspace")
	if strings.Contains(d.view(), "qQaENnpdfcvASR") || !strings.Contains(d.view(), "qQaENnpdfcvAS") {
		t.Fatalf("backspace did not edit search: %q", d.view())
	}
	d.send(panelKey(uv.KeyDelete))
	d.has("qQaENnpdfcvAS")
	d.key("esc")
	d.has("first", "second")
}

func TestKeyboardPanelPickerPageAndCancel(t *testing.T) {
	service := &panelArtistService{driverService: driverService{library: []music.Playlist{{ID: "artists", Name: "Artists", Tracks: []music.Track{{URI: "spotify:track:cccccccccccccccccccccc", Title: "Ambiguous"}}}}}}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	model := ui.NewModel(t.Context(), service, ui.Options{DataDir: t.TempDir()})
	d := &driver{t: t, model: model, service: &service.driverService}
	batch, ok := model.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	d.resize(50, 24)
	d.key("enter")
	d.key("a")
	view := d.view()
	if !strings.Contains(view, "One") || !strings.Contains(view, "Two") {
		t.Fatalf("artist picker missing choices: %q", view)
	}
	d.send(panelKey(uv.KeyPgDown))
	if !strings.Contains(d.view(), "Two") {
		t.Fatalf("picker paging lost choice: %q", d.view())
	}
	d.send(panelKey(uv.KeyPgUp))
	d.key("esc")
	d.has("Ambiguous")
	if len(service.actions) != 0 {
		t.Fatalf("picker dispatched playback action: %v", service.actions)
	}
}

func TestOpenAndPassEditorsKeepOrdinaryText(t *testing.T) {
	d := panelDriver(t)
	d.key("m")
	for range 4 {
		d.key("down")
	}
	d.key("enter") // Open Spotify URI editor through the public menu.
	for _, r := range "qQaENnpdfcvASR" {
		d.key(string(r))
	}
	d.has("qQaENnpdfcvASR", "second")
	d.send(panelKey(uv.KeyPgDown))
	d.send(panelKey(uv.KeyDelete))
	d.has("qQaENnpdfcvASR")
	d.key("esc")
	d.has("first", "second")
}
