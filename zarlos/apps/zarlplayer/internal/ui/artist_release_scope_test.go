package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestArtistPagesRespectProviderCompletionAndExactIDs(t *testing.T) {
	const artist = "spotify:artist:0123456789012345678901"
	s := &artistNavigationService{driverService: driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: artist, Name: "Catalog"}}, ArtistState: "ready"}}, pages: map[string]music.AlbumPage{artist: {Offset: 0, NextOffset: -1, Complete: false, Scope: "legacy-artist-releases-fallback", Albums: []music.SavedItem{{ID: "spotify:album:AAAAAAAAAAAAAAAAAAAAAA", Name: "Upper CASE"}, {ID: "spotify:album:aaaaaaaaaaaaaaaaaaaaaa", Name: "Lower CASE"}}}}}
	d := artistNavigationDriver(t, s)
	d.key("tab")
	d.key("enter")
	d.has("Upper CASE", "Lower CASE")
	for range 4 {
		d.key("down")
	}
	if s.readCount(music.ARTIST, artist) != 1 {
		t.Fatalf("unknown legacy cursor requested a provider page: %v", s.reads)
	}
	if !strings.Contains(d.view(), "Upper CASE") || !strings.Contains(d.view(), "Lower CASE") {
		t.Fatal("case-sensitive album IDs collapsed")
	}
}
