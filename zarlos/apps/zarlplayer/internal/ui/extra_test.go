package ui_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestLongListSelectionRemainsVisible(t *testing.T) {
	tracks := make([]music.Track, 100)
	for i := range tracks {
		tracks[i] = music.Track{URI: strconv.Itoa(i), Title: fmt.Sprintf("Visible row %03d", i)}
	}
	d := newDriver(t, &driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: tracks}}}, ui.Options{})
	d.resize(80, 24)
	d.key("enter")
	for range 99 {
		d.key("j")
	}
	d.has("Visible row 099")
}
func TestWeeklyPolicyUsesCurrentPlaylistIdentity(t *testing.T) {
	id := "spotify:playlist:0123456789012345678901"
	f := &driverService{library: []music.Playlist{{ID: id, Name: "Weekly"}}}
	d := newDriver(t, f, ui.Options{})
	d.key("enter")
	d.key("m")
	for range 3 {
		d.key("down")
	}
	d.key("enter")
	if len(f.actions) != 1 || f.actions[0].Kind != "weekly" || f.actions[0].Track.URI != id {
		t.Fatalf("weekly actions: %+v", f.actions)
	}
}
func TestUnchangedArtworkIsNotRetransmitted(t *testing.T) {
	// Exercise the exported graphics writer, including terminal clear/repaint.
	out := &strings.Builder{}
	g := ui.NewGraphicsOutput(out)
	data := []byte("valid image bytes")
	frame := ui.GraphicsFrame(2, 2, 8, 4, data)
	placement := ui.GraphicsPlacement(2, 2, 8, 4, data)
	g.Publish(frame, placement, "text")
	g.WriteString("\x1b[?1049htext")
	offset := out.Len()
	g.WriteString("updated progress")
	if tail := out.String()[offset:]; strings.Contains(tail, "a=d,d=") || strings.Contains(tail, "a=t,") {
		t.Fatalf("unchanged image retransmitted: %q", tail)
	}
	offset = out.Len()
	g.WriteString("\x1b[2J")
	if tail := out.String()[offset:]; !strings.Contains(tail, "a=p,i=") || strings.Contains(tail, "a=t,") || strings.Contains(tail, "a=d,d=") {
		t.Fatalf("erased image not repainted: %q", tail)
	}
}
func TestTerminalControlInMetadataIsStripped(t *testing.T) {
	f := &driverService{playback: music.Playback{Ready: true, Track: music.Track{URI: "track", Title: "safe\x1b]52;c;bad\x07 title"}}}
	d := newDriver(t, f, ui.Options{})
	if strings.Contains(d.model.View().Content, "52;c;") {
		t.Fatal("terminal injection in track metadata")
	}
}
func TestArtworkHasNoTitleAndOtherUIHeadingsAreLowerCase(t *testing.T) {
	f := &driverService{playback: music.Playback{Ready: true, Track: music.Track{URI: "track", Title: "Song CASE", Artist: "Artist CASE"}}}
	d := newDriver(t, f, ui.Options{})
	normal := d.view()
	for _, label := range []string{"ARTWORK", "SONG DETAILS", "SPECTRUM"} {
		if strings.Contains(normal, label) {
			t.Fatalf("redundant label %q", label)
		}
	}
	if !strings.Contains(normal, "Song CASE") || !strings.Contains(normal, "Artist CASE") || !strings.Contains(normal, "playlists") || !strings.Contains(normal, "artists") || !strings.Contains(normal, "albums") || strings.Contains(normal, "Library") {
		t.Fatalf("metadata casing or headings changed: %s", normal)
	}
	d.key("f")
	full := d.view()
	if strings.Contains(strings.Split(full, "\n")[0], "artwork") || strings.Contains(full, "ARTWORK") {
		t.Fatal("artwork category title retained")
	}
	d.key("esc")
	d.key("h")
	if view := d.view(); !strings.Contains(view, "help") || strings.Contains(view, "HELP") {
		t.Fatal("help title not lower case")
	}
}

type failedLibraryService struct{ driverService }

func (f *failedLibraryService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION {
		return music.Result{}, errors.New("loading saved playlists…")
	}
	return f.driverService.Get(ctx, kind, id, q)
}
func TestUnknownLibraryStateDoesNotRenderEmptySuccess(t *testing.T) {
	d := controlsDriver(t, &failedLibraryService{})
	batch := d.model.Init()()
	// Use the real initial provider command, not an internal loaded message.
	if b, ok := batch.(tea.BatchMsg); ok && len(b) > 0 {
		d.send(b[0]())
	} else {
		t.Fatal("missing provider load")
	}
	view := d.view()
	if strings.Contains(view, "0 saved playlists") || !strings.Contains(view, "connect or unlock via m me") {
		t.Fatalf("disconnected library action absent: %s", view)
	}
}
