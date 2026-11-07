package ui_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func coreRenderRows(d *driver) []string {
	d.t.Helper()
	rows := strings.Split(ansi.Strip(galleryScreen(d.model.View().Content, 80, 24).Render()), "\n")
	if len(rows) < 24 {
		d.t.Fatalf("rendered %d rows, want %d", len(rows), 24)
	}
	return rows[:24]
}

func TestHeaderAndProgressOrder(t *testing.T) {
	s := &driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "Favorites", Tracks: []music.Track{{Title: "Long Night", Artist: "A"}}}}, playback: music.Playback{Track: music.Track{Title: "Song", URI: "track", DurationMS: 60000}, PositionMS: 30000}}
	d := idleFixture(t, &idleService{driverService: *s}, 80, 24)
	d.pulse()
	lines := coreRenderRows(d)
	view := strings.Join(lines, "\n")
	for _, label := range []string{"ARTWORK", "SONG DETAILS", "SPECTRUM"} {
		if strings.Contains(view, label) {
			t.Fatalf("redundant category label %q", label)
		}
	}
	if !strings.Contains(lines[0], "Song") || !strings.HasSuffix(lines[23], "0% ○") || !strings.Contains(lines[5], "0:30 / 1:00") {
		t.Fatalf("metadata/icon/progress not placed in header:\n%s", view)
	}
	if strings.Contains(lines[1], strings.Repeat("─", 80)) || !strings.Contains(lines[6], "playlists") {
		t.Fatalf("obsolete top separator or missing library headings:\n%s", view)
	}
	if !strings.Contains(lines[0], "Song") {
		t.Fatal("now-playing details missing from header media band")
	}
}

func TestSmallViewsAndNoSyntheticSpectrum(t *testing.T) {
	s := &idleService{}
	d := idleFixture(t, s, 80, 24)
	for w := range 20 {
		for h := range 8 {
			d.resize(w, h)
			_ = galleryScreen(d.model.View().Content, w, h).Render()
		}
	}
	d.resize(80, 24)
	if strings.Contains(strings.Join(coreRenderRows(d), "\n"), "▁") {
		t.Fatal("synthetic spectrum")
	}
	d.key("f")
	if strings.Contains(strings.Join(coreRenderRows(d), "\n"), "F4 / esc return") {
		t.Fatal("persistent shortcut footer in art view")
	}
}

func TestArtTransportAndActions(t *testing.T) {
	s := &driverService{library: []music.Playlist{{ID: "one", Name: "Favorites", Tracks: []music.Track{{URI: "item", Title: "Item"}}}}, playback: music.Playback{Track: music.Track{URI: "item", Title: "Item", Artist: "Artist", Album: "Album"}, PositionMS: 9000, Volume: 40}}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	session.AttachGraphics(&bytes.Buffer{})
	d := &driver{t: t, model: session, service: s}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) < 3 {
		t.Fatal("missing startup commands")
	}
	d.send(batch[0]())
	d.pulse()
	d.resize(80, 24)
	d.key("enter")
	d.key("f")
	artRows := coreRenderRows(d)
	if !strings.Contains(artRows[0], "⏸") || !strings.Contains(artRows[2], "Artist - Album - Item") {
		t.Fatalf("art transport/caption missing: %q / %q", artRows[0], artRows[2])
	}
	for _, tc := range []struct {
		key, kind string
		value     int64
	}{{"space", "toggle", 0}, {"[", "seek", 4000}, {"]", "seek", 14000}, {"+", "volume", 45}, {"-", "volume", 35}} {
		cmd := d.send(tea.KeyPressMsg{Text: tc.key})
		if cmd == nil {
			t.Fatalf("no %s action", tc.key)
		}
		d.run(cmd)
		a := s.actions[len(s.actions)-1]
		if a.Kind != tc.kind || a.Value != tc.value {
			t.Fatalf("%s: %+v", tc.key, a)
		}
	}
	d.key("esc")
	if !strings.Contains(d.view(), "Item") {
		t.Fatal("hidden list changed")
	}
	before := strings.Contains(d.view(), "tracks")
	d.key("a")
	if !before || !strings.Contains(d.view(), "tracks") || len(s.actions) != 5 {
		t.Fatal("a should not open actions or send an action")
	}
	cmd := d.send(tea.KeyPressMsg{Text: "e"})
	if cmd == nil {
		t.Fatal("no enqueue action")
	}
	d.run(cmd)
	if len(s.actions) != 6 || s.actions[5].Kind != "enqueue" || s.actions[5].Track.URI != "item" {
		t.Fatal(s.actions)
	}
}

func TestArtworkOutputSerializedOffline(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "terminal")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	s := &driverService{}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	o := session.AttachGraphics(file)
	pixels := []byte("offline native image")
	frame := ui.GraphicsFrame(10, 3, 8, 4, pixels)
	if frame == "" {
		t.Fatal("demo has no native image")
	}
	placement := ui.GraphicsPlacement(10, 3, 8, 4, pixels)
	o.Publish(frame, placement, "screen")
	if _, err = o.Write([]byte("\x1b[?1049htext")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("text"+ui.GraphicsTransmission(frame)+placement)) {
		t.Fatal("native image not serialized after text")
	}
	if _, err = o.Write([]byte("\x1b[?1049l")); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("a=d,d=I,i=")) || !bytes.HasSuffix(data, []byte("\x1b[?1049l")) {
		t.Fatal("image not cleared before exit")
	}
}
