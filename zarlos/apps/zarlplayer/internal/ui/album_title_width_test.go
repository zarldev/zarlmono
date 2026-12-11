package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

const albumWidthID = "spotify:album:0123456789012345678901"
const playlistWidthID = "spotify:playlist:0123456789012345678901"

func widthDriver(t *testing.T, tracks []music.Track, album bool) *driver {
	t.Helper()
	id := playlistWidthID
	if album {
		id = albumWidthID
	}
	f := &driverService{library: []music.Playlist{{ID: id, Name: "Width fixture", Tracks: tracks}}, playback: music.Playback{Ready: true}, collections: music.Collections{ArtistState: "ready", AlbumState: "ready"}}
	if album {
		f.collections.Albums = []music.SavedItem{{ID: id, Name: "Width fixture"}}
	}
	d := newNavigationSessionDriver(t, f, ui.Options{})
	d.pulse()
	d.resize(100, 16)
	if album {
		d.key("tab")
		d.key("tab")
	}
	d.has("Width fixture")
	d.key("enter")
	waitForNavigationView(t, d, tracks[0].Title[:min(10, len(tracks[0].Title))])
	return d
}

func widthHeading(view string) string {
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "title") && strings.Contains(line, "artist") {
			return line
		}
	}
	return ""
}

func TestAlbumTrackTableGivesTitlePriority(t *testing.T) {
	tracks := []music.Track{{URI: "track", Title: "A title longer than fifteen cells", Artist: "Artist CASE", Album: "Album CASE", DurationMS: 422000}}
	album := widthDriver(t, tracks, true)
	playlist := widthDriver(t, tracks, false)
	for _, tc := range []struct{ width, title int }{{80, 32}, {100, 48}, {120, 60}} {
		album.resize(tc.width, 16)
		playlist.resize(tc.width, 16)
		view := album.view()
		heading := widthHeading(view)
		at, artist := strings.Index(heading, "title"), strings.Index(heading, "artist")
		if at < 0 || artist-at-1 != tc.title {
			t.Fatalf("width%d album title room=%d want%d: %q", tc.width, artist-at-1, tc.title, heading)
		}
		for _, want := range []string{"A title longer than fifteen cell", "Artist CASE", "Album CASE", "7:02"} {
			if !strings.Contains(view, want) {
				t.Fatalf("width%d widening dropped %q: %s", tc.width, want, view)
			}
		}
		playlistHeading := widthHeading(playlist.view())
		playlistTitle := strings.Index(playlistHeading, "artist") - strings.Index(playlistHeading, "title") - 1
		if playlistTitle >= tc.title {
			t.Fatalf("width%d album title did not gain room: album %q playlist %q", tc.width, heading, playlistHeading)
		}
	}
}

func TestAlbumTrackTitlePriorityKeepsBoundsDatesAndNumbers(t *testing.T) {
	tracks := make([]music.Track, 120)
	for i := range tracks {
		tracks[i] = music.Track{URI: fmt.Sprintf("track:%d", i), Title: fmt.Sprintf("Title %03d 東京🌙 longer album version", i), Artist: "Artist CASE", Album: "Album CASE", DurationMS: 60000, AddedAt: time.Now().Add(-time.Hour)}
	}
	d := widthDriver(t, tracks, true)
	for range 109 {
		d.key("down")
	}
	for w := 1; w <= 140; w++ {
		d.resize(w, 15)
		lines := strings.Split(d.view(), "\n")
		for _, line := range lines {
			if ansi.StringWidth(line) > w {
				t.Fatalf("album row overflow width%d: %q", w, line)
			}
		}
		if w >= 38 && !strings.Contains(strings.Join(lines, "\n"), "110") {
			t.Fatalf("album row number truncated width%d", w)
		}
		if w >= 100 && !strings.Contains(widthHeading(d.view()), "added") {
			t.Fatalf("title allocation dropped dated column width%d", w)
		}
	}
}
