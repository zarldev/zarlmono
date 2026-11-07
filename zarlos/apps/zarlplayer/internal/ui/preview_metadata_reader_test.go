package ui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestHomeAlbumUsesOneSelectedGet(t *testing.T) {
	s := &metadataService{driverService: driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Known"}}}}}
	s.setAlbum(metadataResult("Known", "SQLite", "2020-03", nil))
	d := metadataDriver(t, s)
	metadataAlbumColumn(d)
	metadataWait(t, d, "label: SQLite")
	d.has("released: 2020-03")
	q := s.requests(music.ALBUM, metadataAlbumA)
	if len(q) != 1 || q[0].Policy != music.PreferLocal || q[0].Parts != music.Metadata|music.ArtworkPart {
		t.Fatalf("selected Get queries: %+v", q)
	}
	metadataCallsStable(t, d, s, 1)
}
