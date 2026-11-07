package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// cacheArtistService returns typed Get snapshots, including an explicitly empty
// cached catalogue, rather than synthesizing UI-private load messages.
type cacheArtistService struct {
	driverService
	albums        []music.SavedItem
	err           error
	reads, forces int
}

func (s *cacheArtistService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.ARTIST {
		return s.driverService.Get(ctx, kind, id, q)
	}
	if q.Policy == music.Revalidate {
		s.forces++
	} else {
		s.reads++
	}
	if s.err != nil && s.albums == nil {
		return music.Result{}, s.err
	}
	state := music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}
	if s.err != nil {
		state.RefreshProblem = &music.Problem{Status: "HTTP 503", HTTPStatus: 503}
	}
	return music.Result{Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: id, Albums: s.albums, Complete: true, NextOffset: -1}}, State: state}, nil
}

func cachedArtistDriver(t *testing.T, s *cacheArtistService) *driver {
	t.Helper()
	s.collections = music.Collections{Artists: []music.SavedItem{{ID: "artist-one", Name: "Aurora"}, {ID: "artist-two", Name: "Mira"}}, Albums: []music.SavedItem{{ID: "album-one", Name: "Moon", ArtistIDs: []string{"artist-one"}}}, ArtistState: "ready", AlbumState: "ready"}
	d := remainingPagesDriver(t, s)
	d.key("tab")
	d.key("enter")
	return d
}

func refreshCachedArtist(t *testing.T, d *driver) {
	t.Helper()
	cmd := selectMenu(t, d, 2)
	if cmd == nil {
		t.Fatal("artist refresh command missing")
	}
	d.run(cmd)
}

func TestCachedArtistFailureAndForcedRefresh(t *testing.T) {
	s := &cacheArtistService{albums: []music.SavedItem{{ID: "cached", Name: "Cached full release", ImageURL: "art"}}, err: errors.New("HTTP 503")}
	d := cachedArtistDriver(t, s)
	view := d.view()
	if !strings.Contains(view, "Cached full release") || !strings.Contains(view, "503") || strings.Contains(view, "all albums") || strings.Contains(view, "saved albums (full") || s.reads != 1 {
		t.Fatalf("cached view: %q reads=%d", view, s.reads)
	}
	cmd := selectMenu(t, d, 2)
	if cmd == nil || s.forces != 0 || !strings.Contains(d.view(), "Cached full release") {
		t.Fatal("forced request ran early or blanked rows")
	}
	d.run(cmd)
	if s.forces != 1 || s.reads != 1 || !strings.Contains(d.view(), "Cached full release") {
		t.Fatalf("force lost cache: %q, reads=%d forces=%d", d.view(), s.reads, s.forces)
	}
	for range 100 {
		d.pulse()
	}
	if s.forces != 1 || s.reads != 1 || !strings.Contains(d.view(), "Cached full release") {
		t.Fatal("idle ticks polled artist or changed selection")
	}
}

func TestEmptyCachedCatalogDoesNotShowSavedFallback(t *testing.T) {
	s := &cacheArtistService{albums: make([]music.SavedItem, 0), err: errors.New("HTTP 503")}
	d := cachedArtistDriver(t, s)
	view := d.view()
	if strings.Contains(view, "Moon") || strings.Contains(view, "saved albums (full") || strings.Contains(view, "all albums") || !strings.Contains(view, "albums") || !strings.Contains(view, "503") {
		t.Fatalf("empty cache: %q", view)
	}
	s2 := &cacheArtistService{err: errors.New("HTTP 503")}
	d2 := cachedArtistDriver(t, s2)
	if !strings.Contains(d2.view(), "Moon") || !strings.Contains(d2.view(), "unavailable") {
		t.Fatalf("missing catalogue did not fall back: %q", d2.view())
	}
}

func TestArtistRefreshStaleSelectionAndReorder(t *testing.T) {
	s := &cacheArtistService{albums: []music.SavedItem{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}}
	d := cachedArtistDriver(t, s)
	d.key("down")
	s.albums = []music.SavedItem{{ID: "b", Name: "B"}, {ID: "a", Name: "A"}}
	refreshCachedArtist(t, d)
	d.key("esc")
	d.key("enter")
	if len(s.opens) != 1 || s.opens[0] != "b" {
		t.Fatalf("selection not retained across reorder: %v view=%q", s.opens, d.view())
	}
	d.key("backspace")
	d.key("esc")
	d.key("tab")
	old := d.send(keyPress("enter"))
	if old == nil {
		t.Fatal("artist request absent")
	}
	d.key("esc")
	d.key("down")
	d.key("enter")
	before := d.view()
	d.send(old())
	if d.view() != before {
		t.Fatalf("stale artist result changed view: before=%q after=%q", before, d.view())
	}
}

type passwordlessUIService struct {
	driverService
	pass    string
	calls   int
	warning string
}

func (s *passwordlessUIService) PasswordlessSession() bool { return true }
func (s *passwordlessUIService) SessionStatus() string     { return s.warning }
func (s *passwordlessUIService) Connect(_ context.Context, pass string, _ func(music.AuthCode)) error {
	s.calls++
	s.pass = pass
	return nil
}
func (s *passwordlessUIService) Restore(context.Context) error {
	return errors.New("secret must not be shown")
}

func TestPasswordlessLAndRestoreWarning(t *testing.T) {
	s := &passwordlessUIService{warning: "unlock desktop keyring or connect once"}
	d := menuSessionDriver(t, s, ui.Options{AutoUnlock: true})
	batch := d.model.Init()().(tea.BatchMsg)
	d.send(batch[3]())
	if !strings.Contains(d.view(), s.warning) || strings.Contains(d.view(), "secret") || s.calls != 0 {
		t.Fatalf("restore warning leaked or prompted: %q", d.view())
	}
	cmd := selectMenu(t, d, 0)
	if cmd == nil || strings.Contains(d.view(), "password") {
		t.Fatalf("passwordless connect prompted: %q", d.view())
	}
	d.run(cmd)
	if s.pass != "" || s.calls != 1 {
		t.Fatalf("passwordless connect: pass=%q calls=%d", s.pass, s.calls)
	}
}
