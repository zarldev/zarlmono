package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSelectedGetSharesPreviewAndArtistPane(t *testing.T) {
	s := &metadataService{driverService: driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: metadataArtist, Name: "Artist"}}, Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Row", ArtistIDs: []string{metadataArtist}}}}}}
	s.setAlbum(metadataResult("Canonical", "Verified", "2020", []music.Track{{Title: "Pane song", DurationMS: 1000}}))
	d := metadataDriver(t, s)
	d.key("right")
	d.key("enter")
	metadataWait(t, d, "Row")
	metadataWait(t, d, "label: Verified")
	selected := s.requests(music.ALBUM, metadataAlbumA)
	if len(selected) != 1 || selected[0].Parts != music.Metadata|music.Tracks|music.ArtworkPart {
		t.Fatalf("selected Get: %+v", selected)
	}
	d.key("enter")
	metadataWait(t, d, "Pane song")
	if !strings.Contains(d.view(), "Canonical") {
		t.Fatalf("pane not fed by selected Get:\n%s", d.view())
	}
	q := s.requests(music.ALBUM, metadataAlbumA)
	if len(q) != 2 || q[0].Parts != music.Metadata|music.Tracks|music.ArtworkPart || q[1].Parts != music.Metadata|music.Tracks {
		t.Fatalf("selection and foreground Get: %+v", q)
	}
	metadataCallsStable(t, d, s, 2)
}

func TestSelectedGetCancelOnAccountChange(t *testing.T) {
	s := &metadataService{driverService: driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Row"}}}}, blocked: make(chan struct{}), entered: make(chan struct{}), exited: make(chan struct{})}
	d := metadataDriver(t, s)
	metadataAlbumColumn(d)
	d.pulse()
	select {
	case <-s.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("Get not started")
	}
	s.setPlayback(music.Playback{Account: "next"})
	d.pulse()
	select {
	case <-s.exited:
	case <-time.After(3 * time.Second):
		t.Fatal("old Get not canceled")
	}
	if n := len(s.requests(music.ALBUM, metadataAlbumA)); n == 0 {
		t.Fatal("selected Get missing")
	}
}
