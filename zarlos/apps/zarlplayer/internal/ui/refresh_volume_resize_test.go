package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestVolumeKeysDoNotRefreshAndRetainSpecificRefreshFailure(t *testing.T) {
	s := &layoutAudioService{driverService: driverService{library: []music.Playlist{{ID: "playlist", Name: "P"}}, playback: music.Playback{Ready: true, Playing: true, Volume: 50, Track: music.Track{URI: "track", Title: "Playing"}}}, playlist: music.Playlist{ID: "playlist", Name: "P", Tracks: []music.Track{{URI: "track", Title: "Playing"}}}, problem: &music.Problem{Status: "refresh error (retry later)", HTTPStatus: 429}, actionErr: nil}
	s.problem.Category = "rate_limited"
	s.playlist.RefreshError = "metadata request HTTP 429"
	s.playlist.Status = "refresh error (retry later)"
	d := newLayoutAudioDriver(t, s)
	d.key("enter")
	for _, k := range []string{"+", "-"} {
		d.key(k)
	}
	if len(s.opens) != 1 || len(s.actions) != 2 || s.actions[0].Kind != "volume" || s.actions[0].Value != 55 || s.actions[1].Value != 50 {
		t.Fatalf("volume triggered metadata work or wrong volume: %+v %+v", s.opens, s.actions)
	}
	view := d.view()
	if !strings.Contains(view, "playlist refresh · 429") || !strings.Contains(view, "50%") || strings.Contains(view, "playlist refresh: volume") {
		t.Fatalf("refresh failure confused with volume: %s", view)
	}
	s.actionErr = errors.New("per-app mixer unavailable")
	d.key("+")
	d.has("per-app mixer unavailable")
	s.actionErr = nil
	d.key("+")
	d.key("m")
	for range 9 {
		d.key("down")
	}
	d.key("enter")
	d.has("HTTP 429")
}
func TestSavedErrorIsReadableAndClosesWithoutQuitting(t *testing.T) {
	f := &driverService{collections: music.Collections{ArtistState: "error: saved artists page: invalid status code from collection page: 404", AlbumState: "error: saved albums page: HTTP 403"}}
	d := newDriver(t, f, ui.Options{})
	d.key("tab")
	d.has("HTTP 404")
	d.key("enter")
	d.has("404")
	d.key("esc")
	d.key("tab")
	d.key("enter")
	d.has("403")
	d.key("esc")
	d.key("m")
	for range 9 {
		d.key("down")
	}
	d.key("enter")
	d.has("403")
	// A port in a URL must not be mistaken for a provider HTTP response.
	f.collections.ArtistState = "error: status unavailable at https://example.invalid:443/path"
	d = newDriver(t, f, ui.Options{})
	if strings.Contains(d.view(), "HTTP 443") {
		t.Fatal("invented HTTP status from port")
	}
}
func TestWindowSizeInvalidatesAndReuploadsFullscreenPixels(t *testing.T) {
	// Real Session graphics path: render, resize, and write subsequent terminal frames.
	s := &driverService{playback: music.Playback{Ready: true, Track: music.Track{URI: "track", Title: "Song"}}}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	out := &strings.Builder{}
	writer := session.AttachGraphics(out)
	d := &driver{t: t, model: session}
	d.resize(100, 30)
	d.key("f")
	session.View()
	writer.WriteString("\x1b[?1049h")
	before := out.Len()
	d.resize(110, 32)
	session.View()
	writer.WriteString("resize\n")
	tail := out.String()[before:]
	if strings.Contains(tail, "a=p,i=") && !strings.Contains(tail, "a=t,") {
		t.Fatal("resize only repositioned missing terminal pixels")
	}
	before = out.Len()
	writer.WriteString("navigate\n")
	if strings.Contains(out.String()[before:], "a=t,") {
		t.Fatal("ordinary navigation retransmitted PNG after resize")
	}
}

type retryService struct {
	driverService
	policies []music.ReadPolicy
}

func (f *retryService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	f.policies = append(f.policies, q.Policy)
	return f.driverService.Get(ctx, kind, id, q)
}
func TestOnlyExplicitHomeRefreshReenablesDeniedCollections(t *testing.T) {
	f := &retryService{}
	d := controlsDriver(t, f)
	d.pulse()
	if len(f.policies) != 0 {
		t.Fatalf("automatic poll issued unexpected query: %v", f.policies)
	}
	d.key("m")
	for range 2 {
		d.key("down")
	}
	d.key("enter")
	if len(f.policies) != 1 || f.policies[0] != music.Revalidate {
		t.Fatalf("explicit refresh must revalidate through Get: %v", f.policies)
	}
}
