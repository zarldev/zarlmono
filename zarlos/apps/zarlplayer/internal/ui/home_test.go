package ui_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func homeDriver(t *testing.T) (*driver, *driverService) {
	t.Helper()
	f := &driverService{
		library: []music.Playlist{
			{ID: "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M", Name: "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M", Tracks: []music.Track{{URI: "spotify:track:real"}}},
			{ID: "spotify:playlist:one", Name: "Jazz by Wrong Artist"},
			{ID: "legacy", Name: "Legacy"},
			{ID: "spotify:album:cached", Name: "Cached Album"},
			{ID: "spotify:track:cached", Name: "Cached Track"},
		},
		collections: music.Collections{
			Artists:     []music.SavedItem{{ID: "artist-one", Name: "Aurora"}, {ID: "artist-two", Name: "Mira"}},
			Albums:      []music.SavedItem{{ID: "album-one", Name: "Moon", Artist: "Aurora", ArtistIDs: []string{"artist-one"}}, {ID: "album-two", Name: "Sun", Artist: "Mira", ArtistIDs: []string{"artist-two"}}},
			ArtistState: "ready", AlbumState: "ready",
		},
		playback: music.Playback{Ready: true},
	}
	d := newDriver(t, f, ui.Options{})
	d.resize(80, 18)
	d.key("space")
	return d, f
}

func homeFilter(d *driver, query string) {
	d.t.Helper()
	d.key("s")
	for _, c := range query {
		d.key(string(c))
	}
	d.key("enter")
}

func TestHomeRowsSavedMembershipAndFiltering(t *testing.T) {
	d, f := homeDriver(t)
	view := d.view()
	for _, want := range []string{"Jazz by Wrong Artist", "Legacy", "Aurora", "Mira", "Moon", "Sun"} {
		if !strings.Contains(view, want) {
			t.Fatalf("saved member %q absent: %s", want, view)
		}
	}
	for _, excluded := range []string{"Cached Album", "Cached Track", "37i9dQZF1DXcBWIGoYBM5M"} {
		if strings.Contains(view, excluded) {
			t.Fatalf("cached/URI context %q leaked into saved rows: %s", excluded, view)
		}
	}
	if len(f.library) != 5 || f.library[0].Tracks[0].URI != "spotify:track:real" {
		t.Fatal("display filter changed provider playback source")
	}
	homeFilter(d, "aUrOrA")
	view = d.view()
	if !strings.Contains(view, "Aurora") || !strings.Contains(view, "Moon") || strings.Contains(view, "Mira") || strings.Contains(view, "Sun") || strings.Contains(view, "Jazz by Wrong Artist") {
		t.Fatalf("case-insensitive artist/album filter included wrong membership: %s", view)
	}
	d.key("tab")
	d.key("tab")
	d.key("enter")
	if len(f.opens) != 1 || f.opens[0] != "album-one" {
		t.Fatalf("filtered album identity: %v", f.opens)
	}
	d.key("backspace")
	d.key("s")
	for range len("aUrOrA") {
		d.key("backspace")
	}
	for _, c := range "wrong artist" {
		d.key(string(c))
	}
	d.key("enter")
	view = d.view()
	if !strings.Contains(view, "Jazz by Wrong Artist") || strings.Contains(view, "Aurora") || strings.Contains(view, "Moon") || strings.Contains(view, "Mira") {
		t.Fatalf("playlist metadata leaked into saved collections: %s", view)
	}
	if f.collections.Albums[0].Name != "Moon" || f.collections.Albums[0].ArtistIDs[0] != "artist-one" {
		t.Fatal("filter mutated provider collection")
	}
}

func TestHomeFocusAndArtistMembership(t *testing.T) {
	d, f := homeDriver(t)
	d.key("left") // playlists -> albums
	d.key("enter")
	if len(f.opens) != 1 || f.opens[0] != "album-one" {
		t.Fatalf("left wrap did not focus first album: %v", f.opens)
	}
	d.key("backspace")
	d.key("right") // albums -> playlists
	d.key("right") // playlists -> artists
	d.key("enter")
	d.has("Aurora", "Moon")
	if strings.Contains(d.view(), "Sun") {
		t.Fatalf("artist includes unrelated album: %s", d.view())
	}
	d.key("backspace")
	d.key("tab") // artists -> albums
	d.key("enter")
	if len(f.opens) != 2 || f.opens[1] != "album-one" {
		t.Fatalf("focus wrap changed collection selection: %v", f.opens)
	}
}

func TestDrawHomeColumnsAndScrolling(t *testing.T) {
	d, f := homeDriver(t)
	original := d.view()
	if !strings.Contains(original, "Moon") || strings.Contains(original, "長いアルバム名") {
		t.Fatalf("initial home snapshot: %s", original)
	}
	f.collections.Albums = nil
	for i := range 40 {
		f.collections.Albums = append(f.collections.Albums, music.SavedItem{ID: strconv.Itoa(i), Name: fmt.Sprintf("長いアルバム名 %02d — a very long Unicode album title", i)})
	}
	// The existing model keeps its loaded snapshot; a new model loads updated provider state.
	if got := d.view(); got != original {
		t.Fatalf("provider update changed existing home snapshot: before=%q after=%q", original, got)
	}
	d = newDriver(t, f, ui.Options{})
	d.resize(83, 12)
	d.key("tab")
	d.key("tab")
	for range 39 {
		d.key("down")
	}
	lines := strings.Split(strings.TrimSuffix(d.view(), "\n"), "\n")
	if len(lines) != 12 {
		t.Fatalf("view rows: %d", len(lines))
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "playlists") || !strings.Contains(joined, "artists") || !strings.Contains(joined, "albums") || !strings.Contains(joined, "39") || !strings.Contains(joined, "▸") || strings.Contains(joined, " 00 ") {
		t.Fatalf("column scroll/focus missing: %s", joined)
	}
	for y, line := range lines {
		if ansi.StringWidth(line) != 83 {
			t.Fatalf("row %d escapes width: %q", y, line)
		}
	}
	for _, footer := range lines[len(lines)-2:] {
		if strings.Contains(footer, "長いアルバム名") {
			t.Fatalf("album leaked into footer: %q", footer)
		}
	}
	d.key("enter")
	if got := f.opens[len(f.opens)-1]; got != "39" {
		t.Fatalf("scrolled selected album ID = %q", got)
	}
}

func TestHomeEmptyStatesAndArtistDraw(t *testing.T) {
	cases := []struct {
		name        string
		collections music.Collections
		ready       bool
		wants       []string
	}{
		{"empty", music.Collections{ArtistState: "empty", AlbumState: ""}, true, []string{"no saved playlists", "no saved artists", "loading saved albums"}},
		{"disconnected", music.Collections{ArtistState: "empty", AlbumState: "disconnected"}, true, []string{"disconnected"}},
		{"provider error", music.Collections{ArtistState: "empty", AlbumState: "error: provider failed"}, true, []string{"provider failed"}},
		{"locked", music.Collections{ArtistState: "empty"}, false, []string{"unlock"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newDriver(t, &driverService{collections: tc.collections, playback: music.Playback{Ready: tc.ready}}, ui.Options{})
			d.resize(80, 18)
			d.key("space")
			d.has(tc.wants...)
		})
	}
	d := newDriver(t, &driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: "artist-one", Name: "Aurora"}}, ArtistState: "ready", AlbumState: "ready"}, playback: music.Playback{Ready: true}}, ui.Options{})
	d.resize(80, 18)
	d.key("space")
	d.key("tab")
	d.key("enter")
	d.has("Aurora", "albums", "no albums returned for this")
	if strings.Contains(d.view(), "no saved albums") {
		t.Fatalf("artist catalogue empty state confused with saved membership: %s", d.view())
	}
}
