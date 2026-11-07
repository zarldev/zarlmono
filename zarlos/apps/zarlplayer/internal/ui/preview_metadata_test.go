package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPreviewTrackUsesSelectedResultNotPlayback(t *testing.T) {
	const a = "spotify:track:0000000000000000000001"
	const b = "spotify:track:0000000000000000000002"
	s := &metadataService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "List", Tracks: []music.Track{{URI: a, Title: "A"}, {URI: b, Title: "B"}}}}}, tracks: map[string]music.Result{a: {Value: music.TrackDetails{Track: music.Track{URI: a, Title: "Actual", Label: "Selected label", Released: "2022"}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.ArtworkPart}}}}
	s.setPlayback(music.Playback{Track: music.Track{URI: a, Label: "Playing label"}})
	d := metadataDriver(t, s)
	d.key("enter")
	metadataWait(t, d, "label: Selected label")
	if strings.Contains(metadataPreview(d), "Playing label") {
		t.Fatalf("playback leaked into selection:\n%s", d.view())
	}
	d.key("down")
	metadataWait(t, d, "label: —")
	if strings.Contains(metadataPreview(d), "Selected label") {
		t.Fatalf("previous track leaked:\n%s", d.view())
	}
}

func TestPreviewUsesSelectedAlbumResultOnly(t *testing.T) {
	s := &metadataService{driverService: driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: metadataAlbumA, Name: "Row", Label: "Unverified row"}, {ID: metadataAlbumB, Name: "Z Other"}}}}}
	d := metadataDriver(t, s)
	metadataAlbumColumn(d)
	metadataWait(t, d, "label: —")
	if strings.Contains(d.view(), "Unverified row") {
		t.Fatalf("row label fabricated:\n%s", d.view())
	}
	// A fresh selection through Get replaces the unverified row's metadata.
	s.setAlbum(metadataResult("Canonical", "Verified", "2000-02", nil))
	s.setPlayback(music.Playback{Account: "verified"})
	d.pulse()
	metadataWait(t, d, "label: Verified")
	metadataWait(t, d, "released: 2000-02")
	s.setPlayback(music.Playback{Account: "other"})
	d.pulse()
	if strings.Contains(d.view(), "Verified") || !strings.Contains(strings.Join(strings.Fields(d.view()), " "), "label: —") {
		t.Fatalf("previous account's metadata leaked:\n%s", d.view())
	}
}
