package ui_test

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func artistQueueDriver(t *testing.T, s *artistNavigationService) *driver {
	t.Helper()
	s.playback = music.Playback{Ready: true, Queue: []music.Track{{URI: externalTrackOne, Title: "Selected", Artists: []music.Artist{{URI: externalArtistOne, Name: "Cached"}}}}}
	d := artistNavigationDriver(t, s)
	d.pulse()
	d.key("q")
	d.has("Selected")
	return d
}

func TestArtistJumpSingleAndCollaborator(t *testing.T) {
	for _, tc := range []struct {
		name     string
		choices  []music.Artist
		selected string
		picker   bool
	}{
		{"single", []music.Artist{{URI: externalArtistOne, Name: "FIRST"}}, "FIRST", false},
		{"collaboration", []music.Artist{{URI: externalArtistOne, Name: "FIRST"}, {URI: externalArtistTwo, Name: "Second"}}, "Second", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &artistNavigationService{credits: map[string][]music.Artist{externalTrackOne: tc.choices}, pages: map[string]music.AlbumPage{externalArtistOne: {Complete: true, NextOffset: -1}, externalArtistTwo: {Complete: true, NextOffset: -1}}}
			d := artistQueueDriver(t, s)
			cmd := d.send(tea.KeyPressMsg{Text: "a", Code: 'a'})
			if cmd == nil || s.readCount(music.TRACK, externalTrackOne) != 0 {
				t.Fatal("lookup did not defer Get")
			}
			next := d.send(cmd())
			if s.readCount(music.TRACK, externalTrackOne) != 1 {
				t.Fatal("track verification missing")
			}
			if tc.picker {
				d.has("FIRST", "Second")
				d.key("j")
				d.has("Selected")
				d.key("enter")
			} else {
				d.run(next)
			}
			d.has(tc.selected, "albums")
			if s.readCount(music.ARTIST, map[bool]string{true: externalArtistTwo, false: externalArtistOne}[tc.picker]) != 1 || s.plays != 0 || len(s.actions) != 0 {
				t.Fatalf("artist reads=%v plays=%d actions=%v", s.reads, s.plays, s.actions)
			}
		})
	}
}

func TestArtistJumpMissingFailedStaleAndInput(t *testing.T) {
	s := &artistNavigationService{failures: map[music.Kind]error{music.TRACK: errors.New("lookup denied; private=must-not-appear")}}
	s.playback = music.Playback{Ready: true, Queue: []music.Track{{URI: externalTrackOne, Title: "First"}, {URI: "spotify:track:0000000000000000000002", Title: "Second"}}}
	d := artistNavigationDriver(t, s)
	d.pulse()
	d.key("q")
	cmd := d.send(tea.KeyPressMsg{Text: "a", Code: 'a'})
	d.key("down")
	d.send(cmd())
	if strings.Contains(d.view(), "credited artists unavailable") || s.readCount(music.ARTIST, "") != 0 {
		t.Fatal("stale selection navigated")
	}
	d.key("up")
	cmd = d.send(tea.KeyPressMsg{Text: "a", Code: 'a'})
	d.key("esc")
	d.send(cmd())
	if strings.Contains(d.view(), "credited artists unavailable") {
		t.Fatal("stale lookup displayed")
	}
	d.key("q")
	d.key("a")
	d.has("credited artists unavailable")
	if strings.Contains(d.view(), "must-not-appear") || s.readCount(music.ARTIST, "") != 0 || s.plays != 0 {
		t.Fatal("failure leaked identity or opened artist")
	}
	delete(s.failures, music.TRACK)
	d.key("a")
	d.has("no verified credited artist")
	beforeTyping := s.readCount(music.TRACK, externalTrackOne)
	d.key("/")
	d.key("a")
	d.has("a")
	if s.readCount(music.TRACK, externalTrackOne) != beforeTyping {
		t.Fatalf("unexpected reads: %v", s.reads)
	}
}

func TestArtistJumpHomeAndPickerDismiss(t *testing.T) {
	s := &artistNavigationService{credits: map[string][]music.Artist{externalTrackOne: {{URI: externalArtistOne, Name: "One"}, {URI: externalArtistTwo, Name: "Two"}}}, driverService: driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: externalArtistOne, Name: "Followed"}}, Albums: []music.SavedItem{{ID: "spotify:album:0000000000000000000001", Name: "Duet", Artist: "One, Two", ArtistIDs: []string{externalArtistOne, externalArtistTwo}}}, ArtistState: "ready", AlbumState: "ready"}}}
	d := artistNavigationDriver(t, s)
	d.key("tab")
	d.key("a")
	d.has("Followed", "albums")
	if s.readCount(music.TRACK, "") != 0 {
		t.Fatal("home artist unexpectedly verified track")
	}
	d.key("esc")
	d.key("tab")
	d.key("a")
	d.has("select an artist or a track")
	if s.readCount(music.ARTIST, externalArtistTwo) != 0 {
		t.Fatal("ambiguous album guessed artist")
	}
	// A queue track with multiple verified credits must allow repeated cancellation.
	s.playback = music.Playback{Ready: true, Queue: []music.Track{{URI: externalTrackOne, Title: "Selected"}}}
	d.pulse()
	d.key("q")
	for range 2 {
		d.key("a")
		d.has("One", "Two")
		d.key("esc")
		if strings.Contains(d.view(), "Select artist") {
			t.Fatal("picker not dismissed")
		}
	}
	if s.plays != 0 || len(s.actions) != 0 {
		t.Fatal("picker dismissal changed playback")
	}
}

func TestArtistJumpCachedCreditsWithoutProviderVerification(t *testing.T) {
	s := &artistNavigationService{}
	d := artistQueueDriver(t, s)
	d.key("a")
	d.has("no verified credited artist")
	if s.readCount(music.TRACK, externalTrackOne) != 1 || s.readCount(music.ARTIST, "") != 0 || s.plays != 0 {
		t.Fatal("cached credits bypassed verification")
	}
}
