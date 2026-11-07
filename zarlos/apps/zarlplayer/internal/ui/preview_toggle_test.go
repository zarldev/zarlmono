package ui_test

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func toggleParityFixture(t *testing.T) (*driver, *bytes.Buffer, *ui.GraphicsOutput) {
	t.Helper()
	return durationParityDriver(t, []music.Track{{URI: durationTrackA, Title: "First", Artist: "Artist", ImageURL: "A"}, {URI: durationTrackB, Title: "Second", Artist: "Other", ImageURL: "B"}}, durationParityArt("A"))
}
func TestTogglePreviewBoundsAndSelection(t *testing.T) {
	d, _, _ := toggleParityFixture(t)
	d.key("down")
	durationParityWait(t, d, "Second")
	if rows := durationParityRows(d); rows[15] != strings.Repeat("─", 80) {
		t.Fatalf("initial divider %q", rows[15])
	}
	d.key("v")
	hidden := durationParityRows(d)
	if hidden[15] == strings.Repeat("─", 80) || strings.Contains(strings.Join(hidden[16:22], "\n"), "artist: Other") {
		t.Fatal("hidden divider or details")
	}
	d.key("up")
	d.key("v")
	shown := durationParityRows(d)
	if shown[15] != strings.Repeat("─", 80) || !strings.Contains(shown[16], "First") {
		t.Fatalf("show did not restore current selection: %q", shown[16])
	}
}
func TestTogglePreviewInputAndFullscreen(t *testing.T) {
	for _, key := range []string{"/", "o", "p"} {
		t.Run(key, func(t *testing.T) {
			d, _, _ := toggleParityFixture(t)
			d.key(key)
			d.key("v")
			if !strings.Contains(d.view(), strings.Repeat("─", 80)) {
				t.Fatalf("%s swallowed v as toggle:\n%s", key, d.view())
			}
		})
	}
	d, _, _ := toggleParityFixture(t)
	d.key("f")
	before := d.view()
	d.key("v")
	if d.view() != before {
		t.Fatal("v changed fullscreen")
	}
}
func TestTogglePreviewCacheAndNativePlacement(t *testing.T) {
	d, out, g := toggleParityFixture(t)
	durationParityWait(t, d, "First")
	initial := durationParityWaitArtwork(t, d, out, g)
	if !strings.Contains(initial, "a=p,") {
		t.Fatal("missing native placement")
	}
	d.key("v")
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2J")
	if strings.Contains(out.String(), "a=t,") || strings.Contains(out.String(), "a=p,i=") {
		t.Fatalf("hidden native output: %q", out.String())
	}
	d.key("v")
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2J")
	if strings.Contains(out.String(), "a=t,") || !strings.Contains(out.String(), "a=p,") {
		t.Fatalf("reveal failed to reuse art: %q", out.String())
	}
}
func TestTogglePreviewCancelsAndRejectsStaleResult(t *testing.T) {
	s := &blockedDurationParityService{durationParityService: durationParityService{driverService: driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{URI: durationTrackA, Title: "First", ImageURL: "A"}, {URI: durationTrackB, Title: "Second", ImageURL: "B"}}}}, playback: music.Playback{Ready: true}}, art: durationParityArt("B")}, entered: make(chan struct{}, 1), canceled: make(chan struct{}, 1)}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session}
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.resize(80, 24)
	d.key("enter")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		runtime.Gosched()
		select {
		case <-s.entered:
			goto started
		default:
		}
	}
	t.Fatal("artwork loader did not start")
started:
	d.key("v")
	select {
	case <-s.canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("hide did not cancel artwork")
	}
	d.key("down")
	d.key("v")
	durationParityWait(t, d, "Second")
	if strings.Contains(d.view(), "Canonical A") {
		t.Fatal("stale artwork accepted")
	}
}
func TestTogglePreviewPublishesPlacementOnly(t *testing.T) {
	d, out, g := toggleParityFixture(t)
	durationParityWait(t, d, "First")
	_ = durationParityWaitArtwork(t, d, out, g)
	d.key("v")
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2Jhidden")
	if !strings.Contains(out.String(), fmt.Sprintf("a=d,d=i,i=%d", ui.GraphicsPreviewID(durationParityArt("A").PNG))) || strings.Contains(out.String(), "d=A") || strings.Contains(out.String(), "d=I") || strings.Contains(out.String(), "a=t,") {
		t.Fatalf("hide must detach only preview: %q", out.String())
	}
	d.key("v")
	out.Reset()
	d.model.View()
	_, _ = g.WriteString("\x1b[2Jshown")
	if !strings.Contains(out.String(), "a=p,") || strings.Contains(out.String(), "a=t,") || strings.Contains(out.String(), "d=A") || strings.Contains(out.String(), "d=I") {
		t.Fatalf("reveal must reuse art: %q", out.String())
	}
}
