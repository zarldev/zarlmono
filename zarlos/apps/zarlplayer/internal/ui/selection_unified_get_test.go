package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSelectionUnifiedGetFeedsPreviewAndPaneWithoutArtworkGet(t *testing.T) {
	s := &metadataService{driverService: driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: metadataArtist, Name: "Artist"}}, Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Unverified row", ArtistIDs: []string{metadataArtist}}}}}}
	result := metadataResult("Canonical album", "Verified", "2020", []music.Track{{Title: "Song", DurationMS: 245000}})
	result.Value = music.Album{ID: metadataAlbumA, Name: "Canonical album", Label: "Verified", ImageURL: "canonical-cover", Tracks: []music.Track{{Title: "Song", DurationMS: 245000}}}
	result.Artwork = &music.ArtworkComponent{Asset: &music.Artwork{ID: "canonical-cover", PNG: []byte{137, 80, 78, 71}, Width: 2, Height: 2, PreparedVersion: 1}}
	s.setAlbum(result)
	d := metadataDriver(t, s)
	d.key("right")
	d.key("enter")
	metadataWait(t, d, "label: Verified")
	selected := s.requests(music.ALBUM, metadataAlbumA)
	if len(selected) != 1 || selected[0].Policy != music.PreferLocal || selected[0].Parts != music.Metadata|music.Tracks|music.ArtworkPart {
		t.Fatalf("selected Get: %+v", selected)
	}
	d.key("enter")
	metadataWait(t, d, "Song")
	if !strings.Contains(d.view(), "Canonical album") {
		t.Fatalf("canonical Get not shared:\n%s", d.view())
	}
	q := s.requests(music.ALBUM, metadataAlbumA)
	if len(q) != 2 || q[0].Policy != music.PreferLocal || q[0].Parts != music.Metadata|music.Tracks|music.ArtworkPart || q[1].Parts != music.Metadata|music.Tracks {
		t.Fatalf("unified selection and foreground Get: %+v", q)
	}
	if calls := s.requests(music.ARTWORK, "canonical-cover"); len(calls) != 0 {
		t.Fatalf("unexpected artwork Get: %+v", calls)
	}
	metadataCallsStable(t, d, s, 2)
}
