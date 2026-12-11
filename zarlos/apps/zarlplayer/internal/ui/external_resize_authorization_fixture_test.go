package ui_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// resizeAuthorizationService exercises the same long, overlapping authorization
// document as the original rendering fixture, without a browser or real account.
type resizeAuthorizationService struct{ *previewParityService }

func (*resizeAuthorizationService) AuthorizeSavedLibrary(ctx context.Context, showURL func(string)) error {
	showURL("https://accounts.spotify.com/authorize?fixture=" + strings.Repeat("x", 2000))
	<-ctx.Done()
	return ctx.Err()
}

func resizeAuthorizationDriver(t *testing.T) (*driver, *bytes.Buffer, *ui.GraphicsOutput) {
	t.Helper()
	pixels := swapPNG(31)
	track := swapTrack(swapOld, "Old CASE", "resize-cover")
	base := &previewParityService{driverService: driverService{playback: music.Playback{Ready: true, Track: track}, library: []music.Playlist{{ID: "p", Name: "P", Tracks: []music.Track{track}}}}, results: map[string]music.Result{track.URI: swapReady(track, pixels, "AAAAAAAAAA"), track.ImageURL: {Value: music.Artwork{ID: track.ImageURL, PNG: pixels, Width: 2, Height: 2}}}, calls: map[string]int{}}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), &resizeAuthorizationService{previewParityService: base}, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	output := &bytes.Buffer{}
	graphics := session.AttachGraphics(output)
	d := &driver{t: t, model: session}
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.resize(100, 30)
	_, _ = graphics.WriteString("\x1b[?1049h")
	previewParityWait(t, d, func() bool { return strings.Contains(previewParityFlush(d, output, graphics), "a=t,") })
	selectMenu(t, d, 1)
	d.has("spotify library authorization")
	d.key("enter")
	waitAuthView(t, d, "https://accounts.spotify.com/authorize?fixture=")
	return d, output, graphics
}
