package ui_test

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

const durationTrackA = "spotify:track:0000000000000000000001"
const durationTrackB = "spotify:track:0000000000000000000002"

func TestPreviewDurationUnderCover(t *testing.T) {
	tracks := []music.Track{{URI: durationTrackA, Title: "Known", Artist: "Artist", ImageURL: "cover", DurationMS: 245000, AddedAt: time.Now().Add(-24 * time.Hour)}, {URI: durationTrackB, Title: "Unknown", ImageURL: "cover"}}
	d, _, _ := durationParityDriver(t, tracks, durationParityArt("cover"))
	durationParityWait(t, d, "Known")
	rows := durationParityRows(d)
	frame := galleryScreen(d.model.View().Content, 80, 24)
	for x, want := range map[int]string{3: "4", 4: ":", 5: "0", 6: "5"} {
		cell := frame.CellAt(x, 21)
		if cell == nil || cell.Content != want || cell.Style.Fg == nil || cell.Style.Fg == frame.CellAt(12, 21).Style.Fg || cell.Style.Fg == frame.CellAt(12, 16).Style.Fg {
			t.Fatalf("clock cell %d: %+v", x, cell)
		}
	}
	if !strings.Contains(rows[21], "4:05") || strings.Contains(d.view(), "duration:") || strings.Contains(d.view(), "added: ") {
		t.Fatalf("known duration/details:\n%s", d.view())
	}
	if i := strings.Index(rows[21], "4:05"); i != 3 {
		t.Fatalf("clock position=%d row=%q", i, rows[21])
	}
	d.key("down")
	durationParityWait(t, d, "Unknown")
	rows = durationParityRows(d)
	if strings.Contains(rows[21], "0:00") || strings.TrimSpace(rows[21][:10]) != "" {
		t.Fatalf("unknown clock: %q", rows[21])
	}
	frame = galleryScreen(d.model.View().Content, 80, 24)
	for x := range 10 {
		cell := frame.CellAt(x, 21)
		if cell != nil && cell.Content != "" && cell.Content != " " {
			t.Fatalf("unknown clock cell %d: %+v", x, cell)
		}
	}
	d.key("v")
	if strings.Contains(d.view(), "Unknown") && strings.Contains(strings.Join(durationParityRows(d)[16:22], "\n"), "Unknown") {
		t.Fatal("hidden preview still shown")
	}
}

func TestPreviewDurationNativeGeometryAndReuse(t *testing.T) {
	art := durationParityArt("shared")
	tracks := []music.Track{{URI: durationTrackA, Title: "Known", ImageURL: "shared", DurationMS: 245000}, {URI: durationTrackB, Title: "Unknown", ImageURL: "shared"}}
	d, out, g := durationParityDriver(t, tracks, art)
	durationParityWait(t, d, "Known")
	initial := durationParityWaitArtwork(t, d, out, g)
	if !strings.Contains(initial, base64.StdEncoding.EncodeToString(art.PNG)[:20]) || !strings.Contains(initial, "c=10,r=5") || !strings.Contains(initial, "\x1b[17;1H") {
		t.Fatalf("native geometry: %q", initial)
	}
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2J")
	if strings.Contains(out.String(), "a=t,") {
		t.Fatal("view rebuilt upload")
	}
	d.key("down")
	durationParityWait(t, d, "Unknown")
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2J")
	if strings.Contains(out.String(), "a=t,") {
		t.Fatal("same URL rebuilt upload")
	}
	d.key("up")
	durationParityWait(t, d, "Known")
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2J")
	if strings.Contains(out.String(), "a=t,") {
		t.Fatal("restored URL rebuilt upload")
	}
	d.key("v")
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2J")
	if strings.Contains(out.String(), "a=p,i=") {
		t.Fatal("hidden placement")
	}
}

func TestPreviewDurationFallbackThumbnailFits(t *testing.T) {
	art := durationParityArt("cover")
	var cache ui.ArtworkPreviewCache
	cache.Store(art)
	found, ok := cache.Find("cover")
	if !ok || len(found.FallbackRows) != 5 {
		t.Fatalf("fallback: %+v %v", found, ok)
	}
	for i, row := range found.FallbackRows {
		if row != art.FallbackRows[i] || strings.Count(row, "▀") != 10 {
			t.Fatalf("row %d: %q", i, row)
		}
	}
}

func TestPreviewDurationGeometryKeyIgnoresDuration(t *testing.T) {
	art := durationParityArt("same")
	art.Width, art.Height = 1000, 400
	var cache ui.ArtworkPreviewCache
	cache.Store(art)
	cache.Prepare("same", 16)
	first, place := cache.Commands("same", 16)
	if first == "" || place == "" || !strings.Contains(place, "r=2") {
		t.Fatalf("initial geometry: %q", place)
	}
	cache.Prepare("same", 16)
	if f, p := cache.Commands("same", 16); f != first || p != place || cache.Usage().CommandBuilds != 1 {
		t.Fatalf("same art changed: %q %+v", p, cache.Usage())
	}
	tracks := []music.Track{{URI: durationTrackA, Title: "Known", ImageURL: "same", DurationMS: 245000}, {URI: durationTrackB, Title: "Unknown", ImageURL: "same"}}
	d, _, _ := durationParityDriver(t, tracks, art)
	durationParityWait(t, d, "Known")
	d.key("down")
	durationParityWait(t, d, "Unknown")
	if strings.Contains(durationParityRows(d)[21], "0:00") {
		t.Fatal("duration leaked into unknown track")
	}
}

func TestPreviewSameAspectAcrossKindsAndDurations(t *testing.T) {
	art := durationParityArt("shared")
	d, service, out, graphics := durationKindsDriver(t, art)
	visited := 0
	check := func(kind music.Kind, marker string, clock bool) {
		t.Helper()
		commands := durationKindsPlacement(t, d, out, graphics, art, marker)
		if visited == 0 && (!strings.Contains(commands, "a=t,") || !strings.Contains(commands, base64.StdEncoding.EncodeToString(art.PNG)[:20])) {
			t.Fatalf("first kind did not upload shared PNG: %q", commands)
		}
		if visited > 0 && strings.Contains(commands, "a=t,") {
			t.Fatalf("%s reuploaded unchanged shared PNG across kinds: %q", kind, commands)
		}
		visited++
		if clock {
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) && !strings.Contains(durationParityRows(d)[21], "4:05") {
				d.pulse()
				runtime.Gosched()
			}
		}
		durationKindsGet(t, service, kind)
		frame := galleryScreen(d.model.View().Content, 80, 24)
		if clock {
			for x, want := range map[int]string{3: "4", 4: ":", 5: "0", 6: "5"} {
				if c := frame.CellAt(x, 21); c == nil || c.Content != want {
					t.Fatalf("%s clock at %d: %+v\n%s", kind, x, c, d.view())
				}
			}
		} else if strings.Contains(durationParityRows(d)[21], "4:05") {
			t.Fatalf("%s inherited track duration", kind)
		}
	}
	check(music.PLAYLIST, "Playlist", false)
	d.key("tab")
	check(music.ARTIST, "Artist", false)
	d.key("enter")
	check(music.ALBUM, "Album", true) // artist discography album
	d.key("backspace")
	d.key("tab")
	check(music.ALBUM, "Album", false) // saved library album has no pane duration
	d.key("tab")                       // wrap to playlists
	d.key("enter")
	durationParityWait(t, d, "Track")
	check(music.TRACK, "Track", true)
}

func TestPreviewArtistDurationOnlyForCurrentCompletePane(t *testing.T) {
	tracks := []music.Track{{DurationMS: 120000}, {DurationMS: 125000}}
	d, s := albumMigrationDriver(t, tracks)
	durationParityWait(t, d, "4:05")
	s.setAlbum(music.Result{Value: music.Album{ID: paneAlbumA, Name: "Album A", Tracks: []music.Track{{DurationMS: 120000}, {DurationMS: 0}}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}})
	d.pulse()
	if strings.Contains(d.view(), "4:05") {
		t.Fatal("partial durations invented total")
	}
	d.key("down")
	if strings.Contains(d.view(), "4:05") {
		t.Fatal("stale pane duration leaked")
	}
	// A provider finishes a held, complete A result after the cursor moves to B.
	late, held := heldPaneDurationDriver(t)
	held.hold.Store(true)
	held.setAlbum(music.Result{Value: music.Album{ID: paneAlbumA, Name: "Album A", Tracks: tracks}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}})
	deadline := time.Now().Add(3 * time.Second)
	entered := false
	for time.Now().Before(deadline) && !entered {
		late.pulse()
		select {
		case <-held.entered:
			entered = true
		default:
			runtime.Gosched()
		}
	}
	if !entered {
		t.Fatal("held album Get never entered")
	}
	late.key("down")
	if !strings.Contains(late.view(), "Album B") || strings.Contains(late.view(), "4:05") {
		t.Fatalf("wrong selected pane before late result:\n%s", late.view())
	}
	close(held.release)
	select {
	case <-held.completed:
	case <-time.After(3 * time.Second):
		t.Fatal("late provider did not complete")
	}
	for range 10 {
		late.pulse()
	}
	if strings.Contains(late.view(), "4:05") {
		t.Fatalf("late A result injected into B pane:\n%s", late.view())
	}
}
