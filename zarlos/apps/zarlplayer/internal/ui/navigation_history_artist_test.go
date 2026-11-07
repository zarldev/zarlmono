package ui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestPreviousPageArtistAlbumQueueReverse(t *testing.T) {
	f := &driverService{
		library: []music.Playlist{{ID: "spotify:playlist:one", Name: "First playlist", Tracks: []music.Track{{URI: "song", Title: "First song"}}}},
		collections: music.Collections{
			Artists:     []music.SavedItem{{ID: "spotify:artist:one", Name: "One"}},
			Albums:      []music.SavedItem{{ID: "spotify:album:one", Name: "First album", Artist: "One", ArtistIDs: []string{"spotify:artist:one"}}},
			ArtistState: "ready", AlbumState: "ready",
		},
	}
	d := newDriver(t, f, ui.Options{})
	d.key("enter")
	d.has("First playlist", "First song")
	d.key("l")
	d.key("tab")
	d.key("enter")
	d.has("One", "First album")
	d.key("enter")
	d.has("First album")
	d.key("q")
	for _, expected := range []string{"First album", "One", "playlists", "First playlist", "playlists"} {
		d.key("backspace")
		d.has(expected)
	}
	if len(f.opens) < 2 || f.opens[0] != "spotify:playlist:one" || f.opens[1] != "spotify:album:one" {
		t.Fatalf("opened contexts: %v", f.opens)
	}
}
