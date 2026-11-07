package ui_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// queueNavigationService gives saved searches the same 40 distinct rows as the
// playlist, so the cursor can be verified through the public enqueue action.
type queueNavigationService struct {
	*driverService
	tracks []music.Track
}

func (s *queueNavigationService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION && q.Search != "" {
		return music.Result{Value: music.CollectionDetails{Tracks: s.tracks}, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}

func queueNavigationDriver(t *testing.T) (*driver, *driverService) {
	t.Helper()
	tracks := make([]music.Track, 40)
	artists := make([]music.SavedItem, 40)
	for i := range tracks {
		tracks[i] = music.Track{URI: fmt.Sprintf("spotify:track:%02d", i), Title: fmt.Sprintf("Song %02d", i)}
		artists[i] = music.SavedItem{ID: fmt.Sprintf("spotify:artist:%02d", i), Name: fmt.Sprintf("Artist %02d", i)}
	}
	f := &driverService{
		library:     []music.Playlist{{ID: "spotify:playlist:original", Name: "Original playlist", Tracks: tracks}},
		collections: music.Collections{Artists: artists, ArtistState: "ready"},
		playback: music.Playback{Ready: true, Queue: []music.Track{
			{URI: "queue:0", Title: "Queue zero"}, {URI: "queue:1", Title: "Queue one"}, {URI: "queue:2", Title: "Queue two"},
		}},
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := &driver{t: t, model: ui.NewModel(t.Context(), &queueNavigationService{driverService: f, tracks: tracks}, ui.Options{DataDir: t.TempDir()}), service: f}
	batch, ok := d.model.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	d.resize(110, 22)
	d.key("space") // Publish the fixture's playback snapshot, including its queue.
	return d, f
}

func queueEnqueued(t *testing.T, d *driver, f *driverService, title string) {
	t.Helper()
	before := len(f.actions)
	d.key("e")
	if len(f.actions) != before+1 || f.actions[before].Kind != "enqueue" || f.actions[before].Track.Title != title {
		t.Fatalf("restored selection: want %q, actions=%+v", title, f.actions)
	}
}

func TestQueueBackRestoresBrowsingLocation(t *testing.T) {
	for _, back := range []string{"delete", "esc", "backspace"} {
		for _, page := range []string{"Tracks", "Saved Search", "Library"} {
			t.Run(page+"/"+back, func(t *testing.T) {
				d, f := queueNavigationDriver(t)
				switch page {
				case "Tracks":
					d.key("enter")
					d.has("Original playlist", "Song 00")
				case "Saved Search":
					d.key("enter")
					d.key("s")
					for _, c := range "Song" {
						d.key(string(c))
					}
					d.key("enter")
					d.has("saved search", "Song 00")
				case "Library":
					d.key("tab")
					d.key("s")
					for _, c := range "Artist" {
						d.key(string(c))
					}
					d.key("enter")
					d.has("Artist 00")
				}
				for range 25 {
					d.key("down")
				}
				if page == "Library" {
					d.has("Artist 25")
				} else {
					queueEnqueued(t, d, f, "Song 25")
				}
				before := len(f.actions)
				d.key("q")
				d.has("queue", "Queue zero")
				d.key("down")
				d.key("q") // Re-entering Queue must preserve its origin/cursor.
				queueEnqueued(t, d, f, "Queue one")
				d.key(back)
				switch page {
				case "Library":
					d.has("artists", "Artist 25")
					d.key("s") // The restored home filter is prefilled.
					d.has("Artist")
					d.key("esc")
					d.key("enter") // The selected artist, not the playlist, opens.
					d.has("artist", "Artist 25")
				case "Tracks":
					d.has("tracks", "Original playlist", "Song 25")
					queueEnqueued(t, d, f, "Song 25")
				case "Saved Search":
					d.has("saved search", "Song 25")
					queueEnqueued(t, d, f, "Song 25")
				}
				if len(f.playback.Queue) != 3 || f.playback.Queue[1].Title != "Queue one" || len(f.actions) < before {
					t.Fatalf("navigation modified playback queue: %+v", f.playback.Queue)
				}
			})
		}
	}
}

func TestQueueBackRestoresArtistSongAfterPreviewReload(t *testing.T) {
	tracks := make([]music.Track, 18)
	for i := range tracks {
		tracks[i] = music.Track{URI: fmt.Sprintf("spotify:track:%02d", i), Title: fmt.Sprintf("Artist song %02d", i)}
	}
	f := &driverService{
		library:     []music.Playlist{{ID: "spotify:album:one", Name: "Album", Tracks: tracks}},
		collections: music.Collections{Artists: []music.SavedItem{{ID: "spotify:artist:one", Name: "Artist"}}, Albums: []music.SavedItem{{ID: "spotify:album:one", Name: "Album", ArtistIDs: []string{"spotify:artist:one"}}}, ArtistState: "ready", AlbumState: "ready"},
		playback:    music.Playback{Ready: true, Queue: []music.Track{{URI: "queued", Title: "Queued song"}}},
	}
	d := newNavigationSessionDriver(t, f, ui.Options{})
	d.resize(110, 27)
	d.key("tab")
	d.key("enter")
	waitForNavigationView(t, d, "Artist song 00")
	d.key("tab")
	for range 12 {
		d.key("down")
	}
	queueEnqueued(t, d, f, "Artist song 12")
	d.key("q")
	d.has("queue", "Queued song")
	d.pulse() // A Queue preview may replace the selected album preview.
	d.key("delete")
	waitForNavigationView(t, d, "Artist song 12")
	d.has("artist", "Album")
	d.pulse() // Resolve the restored album selection before testing its song action.
	queueEnqueued(t, d, f, "Artist song 12")
}

func TestQueueBackArtworkAndExplicitLibrary(t *testing.T) {
	d, _ := queueNavigationDriver(t)
	d.key("enter")
	d.key("f")
	d.has("0:00 / —")
	d.key("q")
	d.has("queue", "Queue zero")
	d.key("delete")
	d.has("0:00 / —")
	d.key("q")
	d.key("l")
	d.has("playlists", "Original playlist")
	d.key("backspace")
	d.has("queue", "Queue zero")
	d.key("l")
	d.key("q")
	d.key("delete")
	d.has("playlists", "Original playlist")
	if strings.Contains(d.view(), "Queue zero") {
		t.Fatalf("stale Queue origin restored: %s", d.view())
	}
}

func TestQueueBackDoesNotRestoreOtherAccount(t *testing.T) {
	d, f := queueNavigationDriver(t)
	f.playback.Account = "before"
	d.key("space") // Refresh the public playback snapshot.
	d.key("enter")
	d.has("Original playlist")
	d.key("q")
	d.has("queue", "Queue zero")
	f.playback.Account = "after"
	d.key("space")
	before := d.view()
	d.key("backspace")
	if got := d.view(); got != before || !strings.Contains(got, "Queue zero") {
		t.Fatalf("restored another account's location: before=%q after=%q", before, got)
	}
}
