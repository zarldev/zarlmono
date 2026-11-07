package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestPreviewOmitsAddedTimestampButRetainsTrackMetadata(t *testing.T) {
	added := time.Now().Add(-48 * time.Hour)
	d := newDriver(t, &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: durationTrackA, Title: "Song", Artist: "Artist", Album: "Album", AddedAt: added}}}}, collections: music.Collections{Albums: []music.SavedItem{{ID: "album", Name: "Album", Artist: "Artist", AddedAt: added}}}}, ui.Options{})
	d.resize(80, 24)
	d.key("enter")
	d.has("Song", "Artist", "Album")
	if !strings.Contains(strings.Join(strings.Fields(d.view()), " "), "artist: Artist") {
		t.Fatal("track preview artist missing")
	}
	if strings.Contains(d.view(), "added: ") {
		t.Fatal("added timestamp shown")
	}
	d.key("esc")
	d.key("right")
	d.key("right")
	d.has("Album")
	if strings.Contains(d.view(), "saved: ") {
		t.Fatal("saved timestamp shown")
	}
}

func TestPreviewSixRowTrackLayoutAndSemanticColors(t *testing.T) {
	track := music.Track{URI: durationTrackA, Title: "Fluor", Artist: "Sam Goku", Album: "Yulun", Label: "Paryìa", Released: "2026-02-27", DurationMS: 422000}
	d, _, _ := durationParityDriver(t, []music.Track{track}, music.Artwork{})
	durationParityWait(t, d, "Fluor")
	rows := durationParityRows(d)
	if rows[15] != strings.Repeat("─", 80) {
		t.Fatalf("divider: %q", rows[15])
	}
	for _, tc := range []struct {
		row   int
		value string
	}{{17, "artist: Sam Goku"}, {18, "album: Yulun"}, {19, "label: Paryìa"}, {20, "released: 2026-02-27"}} {
		if !strings.Contains(strings.Join(strings.Fields(rows[tc.row]), " "), tc.value) {
			t.Fatalf("row %d: %q", tc.row, rows[tc.row])
		}
	}
	if i := strings.Index(rows[21], "7:02"); i != 3 {
		t.Fatalf("clock position %d: %q", i, rows[21])
	}
	view := d.model.View().Content
	if strings.Contains(view, "duration:") || strings.Contains(view, "label: Paryìa  released:") {
		t.Fatalf("inline fields: %s", view)
	}
	if !strings.Contains(view, "\x1b[") {
		t.Fatal("missing styled rendering")
	}
}

func TestPreviewHeightThresholdAndRawCredits(t *testing.T) {
	s := &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: durationTrackA, Title: "First"}, {URI: durationTrackB, Title: "Next"}}}}, collections: music.Collections{Artists: []music.SavedItem{{ID: "a", Name: "Credit", Artist: "artist: raw"}}}}
	d := newDriver(t, s, ui.Options{})
	d.resize(80, 24)
	d.key("enter")
	for _, h := range []int{20, 21} {
		d.resize(80, h)
		if strings.Contains(d.view(), "artist: ") || durationParityRows(d)[h-9] == strings.Repeat("─", 80) {
			t.Fatalf("height %d stole browser rows:\n%s", h, d.view())
		}
	}
	d.resize(80, 22)
	if !strings.Contains(d.view(), strings.Repeat("─", 80)) {
		t.Fatal("preview missing at 22 rows")
	}
	d.key("esc")
	d.key("right")
	if !strings.Contains(d.view(), "artist: raw") {
		t.Fatalf("raw credit missing:\n%s", d.view())
	}
	d.key("v")
	if strings.Contains(d.view(), "artist: raw") {
		t.Fatal("hidden preview credit")
	}
}
