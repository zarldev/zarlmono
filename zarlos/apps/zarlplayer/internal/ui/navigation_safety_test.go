package ui_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestHistoryFailedNavigationKeepsRootAndFilter(t *testing.T) {
	s := &sortSafetyService{failOpen: true}
	s.library = []music.Playlist{{ID: "one", Name: "Keep one"}, {ID: "two", Name: "Keep two"}, {ID: "other", Name: "Other"}}
	d := sortSafetyDriver(t, s)
	d.key("s")
	for _, r := range "Keep" {
		d.key(string(r))
	}
	d.key("enter")
	d.key("j")
	if !sortSafetyRow(d.view(), "Keep two") || strings.Contains(d.view(), "Other") {
		t.Fatalf("fixture did not select filtered row:\n%s", d.view())
	}
	sortSafetyStep(d, sortSafetyPress(d, "enter"))
	d.key("backspace")
	if !sortSafetyRow(d.view(), "Keep two") || strings.Contains(d.view(), "Other") {
		t.Fatalf("failed navigation or root Backspace changed browsing location:\n%s", d.view())
	}
}

func TestHistoryBackAtRootCancelsPendingNavigation(t *testing.T) {
	s := &sortSafetyService{}
	s.library = []music.Playlist{{ID: "one", Name: "One"}}
	d := sortSafetyDriver(t, s)
	pending := sortSafetyPress(d, "enter")
	if pending == nil {
		t.Fatal("fixture did not start navigation")
	}
	d.key("backspace")
	sortSafetyStep(d, pending)
	if !sortSafetyRow(d.view(), "One") {
		t.Fatal("a navigation canceled by root Backspace completed afterward")
	}
}

func TestHistoryRejectsAsyncNavigationFromPreviousAccount(t *testing.T) {
	s := &sortSafetyService{}
	s.library = []music.Playlist{{ID: "one", Name: "One"}}
	s.playback = music.Playback{Account: "a", Ready: true}
	d := sortSafetyDriver(t, s)
	d.pulse()
	pending := sortSafetyPress(d, "enter")
	if pending == nil {
		t.Fatal("fixture did not start navigation")
	}
	s.playback.Account = "b"
	d.pulse()
	sortSafetyStep(d, pending)
	if !sortSafetyRow(d.view(), "One") {
		t.Fatal("a result from the previous account changed the current page")
	}
}

func TestHistoryReturnKeepsPreparedArtworkCache(t *testing.T) {
	s := &lifecycleArtworkService{assets: map[string]music.Artwork{"fixture": {PNG: artPolicyFixturePNG(t)}}, physical: map[string]int{}, playback: music.Playback{Account: "a", Ready: true}}
	s.driverService.library = []music.Playlist{{ID: "spotify:playlist:one", Name: "Artwork playlist", Tracks: []music.Track{{URI: artworkTrackA, Title: "One", ImageURL: "A"}}}}
	d := newLifecycleArtworkDriver(t, s)
	waitArtworkView(t, d, "▀▀▀")
	_, before := s.counts()
	d.key("q")
	d.key("backspace")
	waitArtworkView(t, d, "▀▀▀")
	_, after := s.counts()
	if !strings.Contains(d.view(), "Artwork playlist") || before["A"] != 1 || after["A"] != 1 {
		t.Fatalf("history return discarded prepared artwork: before=%v after=%v\n%s", before, after, d.view())
	}
}

// safetyRefreshService returns a completed cached artist catalogue and records policy.
type safetyRefreshService struct {
	driverService
	queries []music.Query
}

func (s *safetyRefreshService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.ARTIST {
		if q.Parts&music.ArtistAlbumsPart == 0 {
			return music.Result{Value: music.ArtistDetails{Artist: music.Artist{URI: id}}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
		}
		s.queries = append(s.queries, q)
		return music.Result{Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: id, Offset: q.Offset, NextOffset: -1, Complete: true, Albums: []music.SavedItem{{ID: "album-one", Name: "One"}, {ID: "album-two", Name: "Two"}}}}, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}
func TestHistoryRejoinsPendingArtistRefreshCacheFirst(t *testing.T) {
	s := &safetyRefreshService{driverService: driverService{playback: music.Playback{Ready: true}, collections: music.Collections{Artists: []music.SavedItem{{ID: externalArtistOne, Name: "Artist"}}, ArtistState: "ready"}}}
	d := remainingPagesDriver(t, s)
	d.key("tab")
	d.key("enter")
	d.key("j")
	if !sortSafetyRow(d.view(), "Two") {
		t.Fatal("fixture did not select cached Artist row")
	}
	// A refresh is pending while the user leaves; Back must resume it cache-first.
	d.key("m")
	d.key("j")
	d.key("j")
	pending := sortSafetyPress(d, "enter")
	if pending == nil {
		t.Fatal("refresh did not schedule Get")
	}
	d.key("esc") // Refresh remains in the menu until the user dismisses it.
	d.key("q")
	resume := sortSafetyPress(d, "backspace")
	if resume == nil || !sortSafetyRow(d.view(), "Two") {
		t.Fatalf("pending refresh lost cached Artist page:\n%s", d.view())
	}
	sortSafetyStep(d, resume)
	if len(s.queries) != 2 || s.queries[1].Offset != 0 || s.queries[1].Policy != music.PreferLocal || !sortSafetyRow(d.view(), "Two") {
		t.Fatalf("Back did not resume cache-first refresh: %+v\n%s", s.queries, d.view())
	}
}

func TestHistoryDirectNavigationFromArtworkRestoresArtwork(t *testing.T) {
	for _, route := range []string{"l", "q"} {
		t.Run(route, func(t *testing.T) {
			s := &sortSafetyService{}
			d := sortSafetyDriver(t, s)
			if route == "q" {
				d.key("q")
			}
			d.key("f")
			d.key(route)
			d.key("backspace")
			if !strings.Contains(d.view(), "░░░░") {
				t.Fatalf("same-page artwork navigation lost its origin:\n%s", d.view())
			}
		})
	}
}

func TestHistoryCurrentShortcutStillFollowsPlayingTrack(t *testing.T) {
	s := &sortSafetyService{}
	s.library = []music.Playlist{{ID: "original", Name: "Original", Tracks: []music.Track{{URI: "before", Title: "Before"}}}}
	s.tracks = []music.Track{{URI: "one", Title: "One"}, {URI: "two", Title: "Two"}}
	s.index = 1
	s.playback = music.Playback{Ready: true, Track: s.tracks[1]}
	d := sortSafetyDriver(t, s)
	d.key("enter")
	d.key("c")
	if !sortSafetyRow(d.view(), "Two") {
		t.Fatalf("c did not focus playing row:\n%s", d.view())
	}
	d.key("k")
	d.key("c")
	if !sortSafetyRow(d.view(), "Two") {
		t.Fatal("c stopped focusing playing row")
	}
	s.index = 0
	s.playback.Track = s.tracks[0]
	d.key("c")
	if !sortSafetyRow(d.view(), "One") {
		t.Fatal("c did not follow changed playing track")
	}
	d.key("backspace")
	if !strings.Contains(d.view(), "Original") || !strings.Contains(d.view(), "Before") || len(s.opens) != 1 || len(s.actions) != 0 {
		t.Fatalf("current-context focus lost original history or started provider work: opens=%v actions=%v\n%s", s.opens, s.actions, d.view())
	}
}
