package ui_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestAlbumPaneReadsSelectedSnapshotOnly(t *testing.T) {
	tracks := []music.Track{{URI: "spotify:track:first", Title: "First song", DurationMS: 60000}, {URI: "spotify:track:last", Title: "Last song", DurationMS: 90000}}
	snapshot := music.Result{Value: music.Album{ID: paneAlbumA, Name: "Canonical", Tracks: tracks}, State: music.ReadState{State: music.Stale, Parts: music.Metadata | music.Tracks, RefreshProblem: &music.Problem{Status: "HTTP 503"}}}
	d, service := albumMigrationDriver(t, tracks, snapshot)
	d.has("First song", "cached · refresh unavailable", "Canonical", "2:30")
	d.key("j")
	d.pulse()
	if strings.Contains(d.view(), "First song") {
		t.Fatalf("previous selection leaked: %s", d.view())
	}
	d.resize(60, 24)
	if strings.Contains(d.view(), "First song") {
		t.Fatalf("narrow pane drawn: %s", d.view())
	}
	d.key("e")
	if len(service.actions) != 0 {
		t.Fatalf("narrow pane actionable: %+v", service.actions)
	}
}

func TestAlbumPaneAccountAndUnknownDuration(t *testing.T) {
	tracks := []music.Track{{URI: "spotify:track:known", Title: "Known", DurationMS: 60000}, {URI: "spotify:track:unknown", Title: "Unknown", DurationMS: 0}}
	d, service := albumMigrationDriver(t, tracks)
	for _, line := range strings.Split(d.view(), "\n") {
		if strings.Contains(line, "▸ Album A") && strings.Contains(line, "1:00") {
			t.Fatalf("unknown total duration invented: %s", d.view())
		}
	}
	service.playback.Account = "changed"
	d.pulse()
	d.key("tab")
	d.key("e")
	if len(service.actions) != 0 {
		t.Fatalf("cross-account pane reused: %+v", service.actions)
	}
}

func TestAlbumPaneSelectedScrollAndFooter(t *testing.T) {
	d, service := albumMigrationDriver(t, nil)
	var albums []music.SavedItem
	for i := range 25 {
		albums = append(albums, music.SavedItem{ID: fmt.Sprintf("spotify:album:row:%02d", i), Name: fmt.Sprintf("Release %02d", i), ArtistIDs: []string{paneArtistID}})
	}
	service.setAlbums(albums)
	d.key("backspace")
	d.key("enter")
	d.resize(90, 15)
	for range 23 {
		d.key("down")
	}
	lines := strings.Split(d.view(), "\n")
	if !strings.Contains(strings.Join(lines[:len(lines)-2], "\n"), "▸ Release 23") {
		t.Fatalf("selected album scrolled out of view: %s", d.view())
	}
	if strings.Contains(lines[len(lines)-2], "Release") || strings.Contains(lines[len(lines)-1], "Release") {
		t.Fatalf("pane overwrote footer: %s", d.view())
	}
}
