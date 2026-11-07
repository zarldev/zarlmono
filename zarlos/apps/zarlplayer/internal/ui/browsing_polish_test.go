package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type failingBrowseService struct {
	*driverService
	failure     error
	failLibrary bool
}

func (f *failingBrowseService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if f.failure != nil && (kind == music.ARTIST || kind == music.COLLECTION && f.failLibrary) {
		return music.Result{}, f.failure
	}
	return f.driverService.Get(ctx, kind, id, q)
}

func TestRoutinePlaylistCountHiddenWithoutHidingFailures(t *testing.T) {
	for _, count := range []int{22, 123} {
		f := &driverService{playback: music.Playback{Ready: true}}
		for range count {
			f.library = append(f.library, music.Playlist{ID: "list", Name: "Named playlist"})
		}
		d := newDriver(t, f, ui.Options{})
		if strings.Contains(d.view(), "saved playlists") {
			t.Fatalf("routine count %d shown: %s", count, d.view())
		}
	}
	empty := newDriver(t, &driverService{playback: music.Playback{Ready: true}}, ui.Options{})
	if !strings.Contains(empty.view(), "no saved playlists") || strings.Contains(empty.view(), "0 saved playlists") {
		t.Fatalf("empty state replaced with routine count: %s", empty.view())
	}
	f := &failingBrowseService{driverService: &driverService{playback: music.Playback{Ready: true}}, failure: music.ProblemError{Problem: music.Problem{Status: "playlist discovery failed"}}, failLibrary: true}
	d := browseFailureDriver(t, f)
	if !strings.Contains(d.view(), "playlist discovery failed") {
		t.Fatalf("playlist discovery failure hidden: %s", d.view())
	}
}

// Run the initial public Init command against the fixture without starting timers.
func browseFailureDriver(t *testing.T, f *failingBrowseService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := ui.NewModel(t.Context(), f, ui.Options{DataDir: t.TempDir()})
	d := &driver{t: t, model: m, service: f.driverService}
	batch, ok := m.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	return d
}

func TestPreviewDoesNotRepeatArtistAlbumType(t *testing.T) {
	artistID := "spotify:artist:0123456789012345678901"
	albumID := "spotify:album:0123456789012345678901"
	f := &driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: artistID, Name: "Artist CASE"}}, Albums: []music.SavedItem{{ID: albumID, Name: "Album CASE", Artist: "Actual Artist CASE", ArtistIDs: []string{artistID}, AddedAt: time.Now().Add(-2 * time.Hour)}}}}
	d := newDriver(t, f, ui.Options{})
	d.resize(100, 30)
	d.key("right")
	if view := d.view(); !strings.Contains(view, "Artist CASE") || strings.Contains(view, "artist: artist") {
		t.Fatalf("artist preview repeated type: %s", view)
	}
	d.key("right")
	if view := d.view(); !strings.Contains(view, "Album CASE") || !strings.Contains(view, "Actual Artist CASE") || strings.Contains(view, "album: album") || strings.Contains(view, "saved:") {
		t.Fatalf("album preview lost credit or repeated type/date: %s", view)
	}
	d.key("left")
	d.key("enter")
	if view := d.view(); !strings.Contains(view, "Album CASE") || !strings.Contains(view, "Actual Artist CASE") {
		t.Fatalf("artist-view album preview lost metadata: %s", view)
	}
}

func TestRateLimitedArtistRetainsSavedFallbackWithSimpleHeading(t *testing.T) {
	artistID := "spotify:artist:0123456789012345678901"
	f := &failingBrowseService{driverService: &driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: artistID, Name: "Artist CASE"}}, Albums: []music.SavedItem{{ID: "spotify:album:0123456789012345678901", Name: "Saved album CASE", ArtistIDs: []string{artistID}}}}}, failure: &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}}
	d := browseFailureDriver(t, f)
	d.resize(100, 30)
	d.key("right")
	d.key("enter")
	view := d.view()
	if !strings.Contains(view, "albums") || !strings.Contains(view, "HTTP 429") || !strings.Contains(view, "Saved album CASE") || strings.Contains(view, "all albums") || strings.Contains(view, "saved albums (full") {
		t.Fatalf("rate limit erased saved fallback or simple heading: %s", view)
	}
}
