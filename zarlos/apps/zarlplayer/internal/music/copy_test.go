package music_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestCloneTrackAndTracksDetachArtists(t *testing.T) {
	original := music.Track{URI: "a", Artists: []music.Artist{{Name: "original"}}}
	cloned := music.CloneTrack(original)
	cloned.Artists[0].Name = "changed"
	if original.Artists[0].Name != "original" {
		t.Fatal("CloneTrack aliases artist credits")
	}
	items := []music.Track{original, {URI: "nil"}, {URI: "empty", Artists: []music.Artist{}}}
	copies := music.CloneTracks(items)
	copies[0].Artists[0].Name = "changed"
	copies[0].URI = "changed"
	if items[0].Artists[0].Name != "original" || items[0].URI != "a" {
		t.Fatal("CloneTracks aliases input")
	}
	if copies[1].Artists != nil || copies[2].Artists == nil || music.CloneTracks(nil) != nil || music.CloneTracks([]music.Track{}) == nil {
		t.Fatal("nil and empty slices not preserved")
	}
}
