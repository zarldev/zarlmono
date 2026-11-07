package ui_test

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

const browseArtist = "artist-one"

func browseService(saved []music.SavedItem) *retrievalUIService {
	return &retrievalUIService{driverService: driverService{
		collections: music.Collections{
			Artists: []music.SavedItem{{ID: browseArtist, Name: "Aurora"}},
			Albums:  saved, ArtistState: "ready", AlbumState: "ready",
		},
		playback: music.Playback{Ready: true},
	}}
}

func browseArtistDriver(t *testing.T, s *retrievalUIService) *driver {
	t.Helper()
	d := publicSession(t, s)
	d.key("tab")
	return d
}

func browseArtistGet(t *testing.T, s *retrievalUIService, d *driver) {
	t.Helper()
	cmd := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
	if cmd == nil || !strings.Contains(d.view(), "loading") {
		t.Fatalf("artist did not start a discography request: %q", d.view())
	}
	d.run(cmd)
	queries := s.requests(music.ARTIST, browseArtist)
	if len(queries) != 1 || queries[0].Offset != 0 || queries[0].Policy != music.PreferLocal || queries[0].Parts != music.Metadata|music.ArtistAlbumsPart {
		t.Fatalf("artist provider queries: %+v", queries)
	}
}

func TestArtistFullDiscographyIndependentOfSavedAlbums(t *testing.T) {
	s := browseService([]music.SavedItem{{ID: "album-one", Name: "Moon", ArtistIDs: []string{browseArtist}}})
	s.set(music.ARTIST, browseArtist, music.Result{
		Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: browseArtist, Albums: []music.SavedItem{
			{ID: "spotify:album:saved", Name: "Moon"},
			{ID: "spotify:album:unsaved", Name: "New Release"},
		}, Complete: true, NextOffset: -1}},
		State: music.ReadState{State: music.Ready, Layer: music.Provider, Parts: music.Metadata | music.ArtistAlbumsPart},
	})
	s.set(music.ALBUM, "spotify:album:unsaved", music.Result{
		Value: music.Album{ID: "spotify:album:unsaved", Name: "New Release"},
		State: music.ReadState{State: music.Ready, Layer: music.Provider, Parts: music.Metadata},
	})
	d := browseArtistDriver(t, s)
	browseArtistGet(t, s, d)
	d.has("albums", "Moon", "New Release")
	if !sortSafetyOrder(d.view(), "Moon", "New Release") {
		t.Fatalf("provider discography order: %q", d.view())
	}
	d.key("backspace")
	d.has("Moon")
	if strings.Contains(d.view(), "New Release") {
		t.Fatalf("unsaved release entered saved membership: %q", d.view())
	}
	d.key("enter")
	d.key("down")
	d.key("enter")
	if got := s.requests(music.ALBUM, "spotify:album:unsaved"); len(got) != 1 {
		t.Fatalf("unsaved album did not open by provider ID: %+v", got)
	}
	d.has("New Release")
}

func TestArtistWithoutSavedAlbumsAndUnavailableFallback(t *testing.T) {
	t.Run("provider releases without saved albums", func(t *testing.T) {
		s := browseService(nil)
		s.set(music.ARTIST, browseArtist, music.Result{
			Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: browseArtist, Albums: []music.SavedItem{{ID: "spotify:album:release", Name: "Release"}}, Complete: true, NextOffset: -1}},
			State: music.ReadState{State: music.Ready, Layer: music.Provider, Parts: music.Metadata | music.ArtistAlbumsPart},
		})
		d := browseArtistDriver(t, s)
		browseArtistGet(t, s, d)
		d.has("Release")
		d.key("backspace")
		if strings.Contains(d.view(), "Release") || !strings.Contains(d.view(), "no saved albums") {
			t.Fatalf("full releases changed saved membership: %q", d.view())
		}
	})
	t.Run("authorization required without saved albums", func(t *testing.T) {
		s := browseService(nil)
		s.snapshots = map[music.Kind]map[string]retrievalSnapshot{music.ARTIST: {browseArtist: {err: music.ErrLibraryAuthorizationRequired}}}
		d := browseArtistDriver(t, s)
		browseArtistGet(t, s, d)
		view := d.view()
		for _, want := range []string{"albums", "full discography unavailable", "authorize via m menu"} {
			if !strings.Contains(view, want) {
				t.Fatalf("missing %q in access prompt: %q", want, view)
			}
		}
		if strings.Contains(view, "saved albums (full discography unavailable)") || strings.Contains(view, "no saved albums") {
			t.Fatalf("misleading fallback: %q", view)
		}
	})
	t.Run("saved-only fallback on provider failure", func(t *testing.T) {
		s := browseService([]music.SavedItem{{ID: "album-one", Name: "Moon", ArtistIDs: []string{browseArtist}}})
		s.snapshots = map[music.Kind]map[string]retrievalSnapshot{music.ARTIST: {browseArtist: {err: errors.New("not authorized")}}}
		d := browseArtistDriver(t, s)
		browseArtistGet(t, s, d)
		d.has("albums", "Moon", "unavailable")
		if strings.Contains(d.view(), "New Release") {
			t.Fatalf("provider-only album leaked into saved fallback: %q", d.view())
		}
	})
}

func TestRawPlaylistURIHiddenFromDisplayNotFromPlayback(t *testing.T) {
	const raw = "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M"
	s := &driverService{library: []music.Playlist{
		{ID: raw, Name: raw, Tracks: []music.Track{{URI: "spotify:track:real"}}},
		{ID: "spotify:playlist:one", Name: "Jazz by Wrong Artist", Tracks: []music.Track{{URI: "spotify:track:named", Title: "Named"}}},
	}, playback: music.Playback{Ready: true}}
	d := newDriver(t, s, ui.Options{})
	d.resize(80, 18)
	if view := d.view(); strings.Contains(view, raw) || !strings.Contains(view, "Jazz by Wrong Artist") {
		t.Fatalf("playlist URI display filter: %q", view)
	}
	if len(s.library[0].Tracks) != 1 || s.library[0].Tracks[0].URI != "spotify:track:real" {
		t.Fatalf("display filtering changed playback source: %+v", s.library[0])
	}
	d.key("enter")
	if len(s.opens) != 1 || s.opens[0] != "spotify:playlist:one" {
		t.Fatalf("named playlist did not open real URI: %v", s.opens)
	}
	d.has("Named")
}
