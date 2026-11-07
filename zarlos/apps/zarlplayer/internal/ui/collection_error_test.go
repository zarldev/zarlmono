package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func failureSession(t *testing.T, artistState, albumState string) (*driver, *retrievalUIService) {
	t.Helper()
	s := &retrievalUIService{}
	s.set(music.COLLECTION, "saved", music.Result{Value: music.CollectionDetails{Collections: music.Collections{Artists: []music.SavedItem{{ID: "artist-one", Name: "Cached artist"}}, Albums: []music.SavedItem{{ID: "album-one", Name: "Cached album"}}, ArtistState: artistState, AlbumState: albumState}}, State: music.ReadState{State: music.Ready}})
	return publicSession(t, s), s
}
func TestSavedFailurePriorityAndNoMutation(t *testing.T) {
	d, s := failureSession(t, "ERROR: saved artists page: invalid status code from collection (HTTP status 404)", "error: saved albums page: HTTP 503")
	d.has("Cached artist", "Cached album", "saved artists: HTTP 404")
	d.key("right")
	d.has("saved artists: HTTP 404")
	d.key("right")
	d.has("saved albums: HTTP 503")
	retrievalMenu(d, 9)
	d.has("saved collection error", "HTTP 503")
	if len(s.requests(music.COLLECTION, "saved")) != 1 {
		t.Fatalf("unexpected Get while viewing error: %v", s.requests(music.COLLECTION, "saved"))
	}
	d.key("esc")
	d.has("Cached artist", "Cached album")
}
func TestSavedFailureUnknownDoesNotMislabel(t *testing.T) {
	d, _ := failureSession(t, "disconnected", "loading")
	if strings.Contains(d.view(), "saved artists:") || strings.Contains(d.view(), "saved albums:") {
		t.Fatalf("unknown state reported as failure: %s", d.view())
	}
	d.key("enter")
	if strings.Contains(d.view(), "saved collection error") {
		t.Fatalf("unknown error overlay: %s", d.view())
	}
}
func TestDrawSavedErrorFullDetailAndNarrowTail(t *testing.T) {
	for _, width := range []int{80, 40} {
		t.Run(string(rune('0'+width/40)), func(t *testing.T) {
			d, _ := failureSession(t, "ready", "error: saved albums page: invalid status code from collection API, response status HTTP 404")
			d.resize(width, 18)
			d.key("right")
			d.key("right")
			retrievalMenu(d, 9)
			view := d.view()
			if !strings.Contains(view, "saved collection error") || !strings.Contains(view, "HTTP 404") {
				t.Fatalf("width %d lost error: %s", width, view)
			}
			d.key("j")
			if !strings.Contains(d.view(), "HTTP 404") {
				t.Fatalf("width %d lost trailing status: %s", width, d.view())
			}
		})
	}
}
