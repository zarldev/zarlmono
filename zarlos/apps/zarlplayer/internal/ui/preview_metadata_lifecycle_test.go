package ui_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestAlbumSelectionCancelsAndJoinsWorker(t *testing.T) {
	s := &metadataService{driverService: driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "A"}}}}, blocked: make(chan struct{}), entered: make(chan struct{}), exited: make(chan struct{})}
	d := metadataDriver(t, s)
	metadataAlbumColumn(d)
	d.pulse()
	select {
	case <-s.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("selected Get not started")
	}
	s.setPlayback(music.Playback{Account: "new"})
	d.pulse()
	select {
	case <-s.exited:
	case <-time.After(3 * time.Second):
		t.Fatal("old selection not canceled")
	}
	if len(s.requests(music.ALBUM, metadataAlbumA)) == 0 {
		t.Fatal("no selected album Get")
	}
}
