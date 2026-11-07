package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestAlbumViewSnapshotCoverageAndProblem(t *testing.T) {
	s := &metadataService{driverService: driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Known"}}}}}
	s.setAlbum(music.Result{Value: music.Album{ID: metadataAlbumA, Name: "Known", Tracks: []music.Track{{Title: "not covered"}}}, State: music.ReadState{State: music.Partial, Parts: music.Metadata, RefreshProblem: &music.Problem{Category: "coverage", Status: "requested parts not cached"}}})
	d := metadataDriver(t, s)
	metadataAlbumColumn(d)
	d.key("enter")
	metadataWait(t, d, "Known")
	if strings.Contains(d.view(), "not covered") {
		t.Fatalf("uncovered tracks visible:\n%s", d.view())
	}
	// Navigate away before selecting the stale snapshot through the same public Get.
	d.key("esc")
	s.setAlbum(music.Result{Value: music.Album{ID: metadataAlbumA, Name: "Cached", Tracks: []music.Track{{Title: "known"}}}, State: music.ReadState{State: music.Stale, Parts: music.Metadata | music.Tracks, RefreshProblem: &music.Problem{Status: "refresh unavailable", HTTPStatus: 503}}})
	d.key("enter")
	metadataWait(t, d, "known")
	if !strings.Contains(d.view(), "Cached") {
		t.Fatalf("stale album lost:\n%s", d.view())
	}
	metadataWait(t, d, "playlist refresh · 503 · server")
	// The warning belongs to the opened snapshot, not the library page reached
	// by Backspace. Its public details panel must retain the refresh message.
	d.key("m")
	for range 9 {
		d.key("down")
	}
	d.key("enter")
	d.has("playlist refresh error", "refresh unavailable")
	d.key("backspace")
	d.key("backspace")
	t.Run("missing album is rejected", func(t *testing.T) {
		missing := &metadataService{driverService: driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Missing"}}}}}
		missing.setAlbum(music.Result{State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}})
		view := metadataDriver(t, missing)
		metadataAlbumColumn(view)
		view.key("enter")
		metadataWait(t, view, music.ErrUnsupported.Error())
		if strings.Contains(view.view(), "tracks\n") {
			t.Fatalf("missing album opened as tracks:\n%s", view.view())
		}
	})
}

func TestSelectedLoaderPublishesBeforeNotificationAndReloadsOnce(t *testing.T) {
	done := make(chan struct{})
	s := &metadataService{driverService: driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Row"}}}}}
	s.setAlbum(music.Result{Value: music.Album{ID: metadataAlbumA, Name: "cached", Label: "Cached label"}, State: music.ReadState{State: music.Pending, Parts: music.Metadata | music.ArtworkPart}, Updated: done})
	d := metadataDriver(t, s)
	metadataAlbumColumn(d)
	metadataWait(t, d, "label: Cached label")
	if n := len(s.requests(music.ALBUM, metadataAlbumA)); n != 1 {
		t.Fatalf("initial refetch: %d", n)
	}
	s.setAlbum(metadataResult("fresh", "Fresh label", "2024", nil))
	close(done)
	metadataWait(t, d, "label: Fresh label")
	if n := len(s.requests(music.ALBUM, metadataAlbumA)); n != 2 {
		t.Fatalf("notification refetch: %d", n)
	}
	metadataCallsStable(t, d, s, 2)
}
