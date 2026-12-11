package ui_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type pageCall struct {
	artist  string
	offset  int
	refresh bool
}
type fakePageService struct {
	driverService
	calls []pageCall
	pages map[string]map[int]music.AlbumPage
	err   error
}

func (s *fakePageService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.ARTIST {
		return s.driverService.Get(ctx, kind, id, q)
	}
	if q.Parts&music.ArtistAlbumsPart == 0 {
		return music.Result{Value: music.ArtistDetails{Artist: music.Artist{URI: id}}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	page, found := s.pages[id][q.Offset]
	if q.Policy == music.LocalOnly {
		// A cached continuation probe is not a provider request. A miss must
		// retain the demand cursor without inventing an empty terminal page.
		if !found {
			page = music.AlbumPage{ArtistURI: id, Offset: q.Offset, NextOffset: q.Offset}
		}
		return music.Result{Value: music.ArtistDetails{Albums: page}, State: music.ReadState{State: music.Partial, Layer: music.Local, Parts: q.Parts}}, nil
	}
	s.calls = append(s.calls, pageCall{id, q.Offset, q.Policy == music.Revalidate})
	if s.err != nil {
		if !found {
			page = music.AlbumPage{ArtistURI: id, Offset: q.Offset, NextOffset: q.Offset}
		}
		return music.Result{Value: music.ArtistDetails{Albums: page}, State: music.ReadState{State: music.Stale, Layer: music.Local, Parts: q.Parts, RefreshProblem: &music.Problem{HTTPStatus: 429, Operation: "artist albums"}}}, nil
	}
	return music.Result{Value: music.ArtistDetails{Albums: page}, State: music.ReadState{State: music.Ready, Layer: music.Provider, Parts: q.Parts}}, nil
}
func makePage(artist string, offset, next, count int) music.AlbumPage {
	p := music.AlbumPage{ArtistURI: artist, Offset: offset, NextOffset: next, Complete: next == -1}
	for i := range count {
		p.Albums = append(p.Albums, music.SavedItem{ID: fmt.Sprintf("album-%d", offset+i), Name: fmt.Sprintf("Release %d", offset+i)})
	}
	return p
}
func remainingPageDriver(t *testing.T, s *fakePageService) *driver {
	t.Helper()
	s.collections = music.Collections{Artists: []music.SavedItem{{ID: "artist-one", Name: "Artist One"}, {ID: "artist-two", Name: "Artist Two"}}, Albums: []music.SavedItem{{ID: "album-one", Name: "Saved Album"}}, ArtistState: "ready", AlbumState: "ready"}
	s.playback = music.Playback{Ready: true}
	d := remainingPagesDriver(t, s)
	d.key("tab")
	d.resize(90, 60)
	return d
}
func remainingPageTick(d *driver) {
	d.t.Helper()
	batch := d.model.Init()().(tea.BatchMsg)
	cmd := d.send(batch[2]())
	if cmd == nil {
		return
	}
	var deliver func(tea.Msg)
	deliver = func(message tea.Msg) {
		if children, ok := message.(tea.BatchMsg); ok {
			for _, child := range children {
				if child != nil {
					deliver(child())
				}
			}
			return
		}
		d.send(message)
	}
	if children, ok := cmd().(tea.BatchMsg); ok {
		for _, child := range children[1:] {
			if child != nil {
				deliver(child())
			}
		}
	}
}
func TestArtistDemandPagingAndRefresh(t *testing.T) {
	s := &fakePageService{pages: map[string]map[int]music.AlbumPage{"artist-one": {0: makePage("artist-one", 0, 10, 10), 10: makePage("artist-one", 10, -1, 2)}}}
	d := remainingPageDriver(t, s)
	d.key("enter")
	d.has("Release 0", "Release 9")
	if len(s.calls) != 1 || s.calls[0] != (pageCall{"artist-one", 0, false}) {
		t.Fatalf("page zero: %v", s.calls)
	}
	remainingPageTick(d)
	if len(s.calls) != 1 {
		t.Fatalf("idle fetched catalog: %v", s.calls)
	}
	for range 7 {
		d.key("j")
	}
	remainingPageTick(d)
	d.has("Release 10", "Release 11")
	if len(s.calls) != 2 || s.calls[1].offset != 10 {
		t.Fatalf("next page: %v", s.calls)
	}
	d.key("m")
	d.key("down")
	d.key("down")
	d.key("enter")
	if len(s.calls) != 3 || s.calls[2] != (pageCall{"artist-one", 0, true}) {
		t.Fatalf("refresh: %v", s.calls)
	}
}
func TestArtistDemandPageErrorPausesUntilF5(t *testing.T) {
	s := &fakePageService{pages: map[string]map[int]music.AlbumPage{"artist-one": {0: makePage("artist-one", 0, 10, 10)}}}
	d := remainingPageDriver(t, s)
	d.key("enter")
	for range 7 {
		d.key("j")
	}
	s.err = &libraryauth.HTTPError{Status: 429}
	remainingPageTick(d)
	d.has("Release 9", "429")
	for range 4 {
		remainingPageTick(d)
	}
	if len(s.calls) != 2 {
		t.Fatalf("automatic retries: %v", s.calls)
	}
	d.key("m")
	d.key("down")
	d.key("down")
	d.key("enter")
	if len(s.calls) != 3 || !s.calls[2].refresh {
		t.Fatalf("F5 did not retry page zero: %v", s.calls)
	}
}
func TestArtistDemandPageStaleAndDedup(t *testing.T) {
	first := makePage("artist-one", 0, 10, 10)
	second := makePage("artist-one", 10, -1, 1)
	second.Albums = append(second.Albums, first.Albums[0])
	s := &fakePageService{pages: map[string]map[int]music.AlbumPage{"artist-one": {0: first, 10: second}, "artist-two": {0: makePage("artist-two", 0, -1, 0)}}}
	d := remainingPageDriver(t, s)
	stale := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
	if stale == nil {
		t.Fatal("missing artist load command")
	}
	old := stale()
	d.key("esc")
	d.key("down")
	d.key("enter")
	d.send(old)
	if strings.Contains(d.view(), "Release 0") {
		t.Fatalf("stale artist result applied: %s", d.view())
	}
	d.key("esc")
	d.key("up")
	d.key("enter")
	for range 7 {
		d.key("j")
	}
	remainingPageTick(d)
	d.has("Release 10")
	if strings.Count(d.view(), "Release 0") != 1 || len(s.calls) != 4 {
		t.Fatalf("dedup/order or requests: %s / %v", d.view(), s.calls)
	}
}
