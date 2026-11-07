package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type currentContextService struct {
	driverService
	tracks []music.Track
	index  int
}

func (f *currentContextService) PlayingContext() ([]music.Track, int) {
	return append([]music.Track(nil), f.tracks...), f.index
}

func TestJumpToPlayingDoesNotRestartOrResolve(t *testing.T) {
	f := &currentContextService{tracks: []music.Track{{URI: "unavailable:0"}, {URI: "one", Title: "First"}, {URI: "two", Title: "Current"}}, index: 2}
	f.playback = music.Playback{Ready: true, Playing: true, Track: f.tracks[2]}
	d := controlsDriver(t, f)
	d.key("c")
	d.has("Current", "First")
	if strings.Contains(d.view(), "unavailable:0") || len(f.opens) != 0 || len(f.actions) != 0 {
		t.Fatalf("jump resolved or changed playback: %v %v", f.opens, f.actions)
	}
}
func controlsDriver(t *testing.T, s music.Service) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := &driver{t: t, model: ui.NewModel(t.Context(), s, ui.Options{DataDir: t.TempDir()})}
	d.resize(80, 24)
	return d
}
func TestPlaylistCaptionCenteredAndAlbumFormat(t *testing.T) {
	f := &driverService{collections: music.Collections{Albums: []music.SavedItem{{ID: "spotify:album:one", Name: "Album"}}}, library: []music.Playlist{{ID: "spotify:album:one", Name: "Album", Tracks: []music.Track{{URI: "spotify:track:one", Artist: "Artist CASE", Album: "Album CASE"}}}}}
	d := newDriver(t, f, ui.Options{})
	d.resize(80, 24)
	d.key("tab")
	d.key("tab")   // saved albums, not the playlist column
	d.key("enter") // public ALBUM Get supplies the album's tracks
	lines := strings.Split(d.view(), "\n")
	found := false
	for _, line := range lines {
		if at := strings.Index(line, "Artist CASE - Album CASE"); at >= 0 {
			found = true
			if ansi.StringWidth(line[:at]) != (80-ansi.StringWidth("Artist CASE - Album CASE"))/2 || strings.Contains(line, "tracks") {
				t.Fatalf("caption not centered: %q", line)
			}
		}
	}
	if !found || !strings.Contains(d.view(), "tracks") {
		t.Fatalf("missing album pane caption: %s", d.view())
	}
}
func TestPlayingTrackColourIsDistinctFromCursor(t *testing.T) {
	f := &driverService{library: []music.Playlist{{ID: "p", Name: "P", Tracks: []music.Track{{URI: "one", Title: "Playing"}, {URI: "two", Title: "Selected"}}}}, playback: music.Playback{Ready: true, Playing: true, Track: music.Track{URI: "one", Title: "Playing"}}}
	d := newDriver(t, f, ui.Options{})
	d.resize(80, 24)
	d.key("enter")
	d.key("j")
	frame := polishScreen(d, 80, 24)
	playingRow, selectedRow := -1, -1
	for y, line := range strings.Split(d.view(), "\n") {
		if strings.Contains(line, "Playing") && strings.Contains(line, "▶") {
			playingRow = y
		}
		if strings.Contains(line, "Selected") && strings.Contains(line, "▸") {
			selectedRow = y
		}
	}
	if playingRow < 0 || selectedRow < 0 || frame.CellAt(0, playingRow).Content != "▶" || frame.CellAt(0, selectedRow).Content != "▸" || frame.CellAt(1, selectedRow).Content != " " {
		t.Fatalf("playing and cursor markers not distinct: rows %d %d", playingRow, selectedRow)
	}
	playing, selected := frame.CellAt(2, playingRow).Style.Fg, frame.CellAt(2, selectedRow).Style.Fg
	if playing == nil || selected == nil {
		t.Fatal("missing row colours")
	}
	pr, pg, pb, _ := playing.RGBA()
	sr, sg, sb, _ := selected.RGBA()
	if pr == sr && pg == sg && pb == sb {
		t.Fatal("playing row uses cursor colour")
	}
	d.key("k")
	frame = polishScreen(d, 80, 24)
	found := false
	for y, line := range strings.Split(d.view(), "\n") {
		if strings.Contains(line, "Playing") && frame.CellAt(0, y).Content == "▸" && frame.CellAt(1, y).Content == "▶" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("selected playing row lost a marker")
	}
}
func TestSpectrumIncludesLastColumn(t *testing.T) {
	for width := 1; width <= 120; width++ {
		b := uv.NewScreenBuffer(width+3, 4)
		ui.DrawSpectrum(b, uv.Rect(3, 0, width, 4), []float64{1, 1, 1}, polishTheme(t))
		for row := range 4 {
			if b.CellAt(width+2, row).Content != "█" {
				t.Fatalf("missing final spectrum column width=%d row=%d", width, row)
			}
		}
	}
}
func TestProgressPlayPauseIcons(t *testing.T) {
	f := &driverService{playback: music.Playback{Ready: true, Playing: true, Track: music.Track{URI: "track", DurationMS: 60000}}}
	d := newDriver(t, f, ui.Options{})
	check := func(icon string) {
		t.Helper()
		frame := polishScreen(d, 80, 24)
		for row := range 24 {
			if frame.CellAt(1, row).Content == icon && frame.CellAt(0, row).Content == " " {
				return
			}
		}
		t.Fatalf("progress icon %q absent at column 1 with blank column 0: %s", icon, d.view())
	}
	check("▶")
	f.playback.Playing = false
	d.pulse()
	check("⏸")
}
func TestRoutineCacheStatusHiddenButErrorsRetained(t *testing.T) {
	f := &driverService{library: []music.Playlist{{ID: "p", Name: "P"}}}
	d := newDriver(t, f, ui.Options{})
	for _, status := range []string{"cached", "updated", "refreshing", "done", "20 cached tracks"} {
		line := strings.Split(d.view(), "\n")[22] // status lane, not preview metadata
		if strings.Contains(line, status) {
			t.Fatalf("routine status visible in status lane: %q", line)
		}
	}
	// A provider refresh problem is a user-visible failure rather than a routine cache status.
	s := &layoutAudioService{driverService: *f, problem: &music.Problem{Status: "refresh error (retry later)", HTTPStatus: 429}}
	e := newLayoutAudioDriver(t, s)
	if !strings.Contains(e.view(), "429") || !strings.Contains(e.view(), "server") {
		t.Fatalf("real failure hidden: %s", e.view())
	}
}

type waitingRestoreService struct {
	driverService
	entered chan struct{}
}

func (f *waitingRestoreService) Restore(ctx context.Context) error {
	close(f.entered)
	<-ctx.Done()
	return ctx.Err()
}
func TestRestoreWorkerCanBeCancelledAndJoined(t *testing.T) {
	f := &waitingRestoreService{entered: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := ui.NewSession(ctx, f, ui.Options{AutoUnlock: true, DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.entered:
	case <-time.After(time.Second):
		t.Fatal("restore worker did not start")
	}
	cancel()
	done := make(chan struct{})
	go func() { s.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("restore worker did not join")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("restore cancel result: %v", ctx.Err())
	}
}
