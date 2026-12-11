package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func sharedArtModel(t *testing.T) (*driver, *lifecycleArtworkService) {
	t.Helper()
	a := music.Track{URI: artworkTrackA, Title: "First A", ImageURL: "A"}
	b := music.Track{URI: artworkTrackB, Title: "Second B", ImageURL: "B"}
	s := &lifecycleArtworkService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:0000000000000000000001", Name: "Artwork playlist", Tracks: []music.Track{a, b}}}}, assets: map[string]music.Artwork{"fixture": {PNG: artPolicyFixturePNG(t)}}, physical: make(map[string]int)}
	return newLifecycleArtworkDriver(t, s), s
}

func TestSharedPreviewThenHeaderAndBack(t *testing.T) {
	d, s := sharedArtModel(t)
	waitArtworkView(t, d, "Canonical A")
	s.playing(music.Track{URI: artworkTrackA, Title: "Playing A", ImageURL: "A"})
	d.pulse()
	waitArtworkRequest(t, s, music.ARTWORK, "A")
	d.pulse()
	d.has("Playing A")
	s.playing(music.Track{URI: artworkTrackB, Title: "Playing B", ImageURL: "B"})
	d.pulse()
	waitArtworkRequest(t, s, music.ARTWORK, "B")
	s.playing(music.Track{URI: artworkTrackA, Title: "Playing A", ImageURL: "A"})
	d.pulse()
	d.key("down")
	waitArtworkView(t, d, "Canonical B")
	d.key("up")
	waitArtworkView(t, d, "Canonical A")
	d.key("v") // hiding the preview does not evict the shared assets
	d.pulse()
	requests, loads := s.counts()
	selected := 0
	for _, r := range requests {
		if r == string(music.TRACK)+":"+artworkTrackA || r == string(music.TRACK)+":"+artworkTrackB {
			selected++
		}
	}
	if selected != 3 || loads["A"] != 1 || loads["B"] != 1 {
		t.Fatalf("three selections should share two physical loads: selections=%d loads=%v requests=%v", selected, loads, requests)
	}
}

func TestHeaderIgnoresCanceledOldTrackAndEmptyURL(t *testing.T) {
	d, s := sharedArtModel(t)
	s.blockURL = "A"
	s.entered = make(chan struct{}, 1)
	s.canceled = make(chan struct{}, 1)
	s.playing(music.Track{Title: "Old playing", ImageURL: "A"})
	d.pulse()
	select {
	case <-s.entered:
	case <-t.Context().Done():
		t.Fatal("old artwork request never started")
	}
	s.playing(music.Track{Title: "New playing", ImageURL: "B"})
	d.pulse()
	select {
	case <-s.canceled:
	case <-t.Context().Done():
		t.Fatal("old artwork request not canceled")
	}
	waitArtworkRequest(t, s, music.ARTWORK, "B")
	d.has("New playing")
	if strings.Contains(d.view(), "Old playing") {
		t.Fatal("stale playing header displayed")
	}
	_, before := s.counts()
	s.playing(music.Track{Title: "No image", ImageURL: ""})
	d.pulse()
	d.pulse()
	d.has("No image")
	requests, after := s.counts()
	if after["A"] != before["A"] || after["B"] != before["B"] {
		t.Fatalf("empty URL loaded artwork: %v", requests)
	}
	for _, r := range requests {
		if r == string(music.ARTWORK)+":" {
			t.Fatal("empty URL fetched artwork")
		}
	}
}

func TestSharedNewModelViewNoIO(t *testing.T) {
	s := &lifecycleArtworkService{assets: map[string]music.Artwork{"fixture": {PNG: artPolicyFixturePNG(t)}}, physical: make(map[string]int)}
	m := ui.NewModel(t.Context(), s, ui.Options{})
	_ = m.View()
	requests, _ := s.counts()
	if len(requests) != 0 {
		t.Fatalf("static View initiated requests: %v", requests)
	}
}
