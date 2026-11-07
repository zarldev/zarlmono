package ui_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// The fixture drives the public session and runs only commands owned by the test.
func interactionDriver(t *testing.T, s music.Service, opts ui.Options) *driver {
	t.Helper()
	d := menuSessionDriver(t, s, opts)
	d.resize(80, 24)
	return d
}
func interactionLines(d *driver) []string {
	return strings.Split(strings.ReplaceAll(d.view(), "\r\n", "\n"), "\n")
}
func interactionSelect(t *testing.T, d *driver, index int) tea.Cmd {
	t.Helper()
	d.key("m")
	d.key("home")
	for range index {
		d.key("j")
	}
	return d.send(keyPress("enter"))
}
func interactionFooter(t *testing.T, d *driver, w, h int) {
	t.Helper()
	lines := interactionLines(d)
	for _, line := range lines {
		if ansi.StringWidth(line) != w {
			t.Fatalf("width %d, want %d: %q", ansi.StringWidth(line), w, line)
		}
	}
	if len(lines) != h {
		t.Fatalf("rows %d, want %d", len(lines), h)
	}
}

type interactionService struct {
	driverService
	details music.PlaylistDetails
	artists []music.Artist
}

func (s *interactionService) Get(ctx context.Context, k music.Kind, id string, q music.Query) (music.Result, error) {
	if k == music.PLAYLIST {
		return music.Result{Value: s.details, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}}, nil
	}
	if k == music.TRACK && len(s.artists) > 0 {
		return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}, Artists: s.artists}, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}}, nil
	}
	return s.driverService.Get(ctx, k, id, q)
}
func interactionTracks(t *testing.T, s *interactionService) *driver {
	t.Helper()
	id := "spotify:playlist:1234567890123456789012"
	s.driverService.library = []music.Playlist{{ID: id, Name: "Selected CASE", Tracks: []music.Track{{URI: "spotify:track:1234567890123456789012", Title: "Selected CASE", Artist: "Artist", Album: "Album"}}}}
	s.details = music.PlaylistDetails{Playlist: s.driverService.library[0]}
	d := interactionDriver(t, s, ui.Options{})
	d.key("enter")
	return d
}

func TestInteractionPreviewRestoresWithoutViewMutation(t *testing.T) {
	s := &interactionService{}
	d := interactionTracks(t, s)
	before := d.view()
	if !strings.Contains(before, "Selected CASE") {
		t.Fatal("missing selected preview")
	}
	d.key("s")
	d.key("M")
	d.key("i")
	d.key("X")
	d.key("e")
	d.key("D")
	a := d.view()
	b := d.view()
	if a != b || !strings.Contains(a, "MiXeD") {
		t.Fatal("View changed input or cached frame")
	}
	d.key("esc")
	after := d.view()
	if !strings.Contains(after, "Selected CASE") || strings.Contains(after, "MiXeD") {
		t.Fatal("preview did not return")
	}
}
func TestInteractionPlacementAndReservation(t *testing.T) {
	d := interactionDriver(t, &driverService{}, ui.Options{})
	for _, open := range []func(){func() { d.key("m") }, func() { d.key("esc"); d.key("s") }, func() { d.key("esc"); interactionSelect(t, d, 4) }, func() { d.key("esc"); interactionSelect(t, d, 0) }, func() { d.key("esc"); d.key("h") }} {
		open()
		lines := interactionLines(d)
		interactionFooter(t, d, 80, 24)
		if !strings.Contains(d.view(), "────────────────") || !strings.Contains(lines[23], "🔊") || strings.TrimSpace(lines[22]) != "" {
			t.Fatalf("panel divider/footer absent: %q / %q\n%s", lines[23], lines[22], d.view())
		}
	}
	d.key("esc")
	if strings.Contains(d.view(), "settings / actions") {
		t.Fatal("panel did not release view")
	}
}
func TestInteractionDocumentPrivacyAndPaging(t *testing.T) {
	d := interactionDriver(t, &driverService{}, ui.Options{})
	interactionSelect(t, d, 0)
	for _, r := range "éSecret" {
		d.key(string(r))
	}
	if strings.Contains(d.view(), "Secret") || !strings.Contains(d.view(), strings.Repeat("•", len([]rune("éSecret")))) {
		t.Fatal("passphrase visible or mask missing")
	}
	d.key("esc")
	s := &menuStatusService{status: music.RequestStatus{HTTPStatus: 429}}
	e := interactionDriver(t, s, ui.Options{})
	interactionSelect(t, e, 9)
	if !strings.Contains(e.view(), "429") {
		t.Fatal("request error details missing")
	}
	// A long provider error is rendered through the real playlist loader.
	p := &interactionService{}
	p.details.Playlist.RefreshError = strings.Repeat("more details ", 60) + "FINAL"
	p.driverService.library = []music.Playlist{{ID: "spotify:playlist:1234567890123456789012", Name: "Errors"}}
	p.details.Playlist.ID = p.driverService.library[0].ID
	paged := interactionDriver(t, p, ui.Options{})
	paged.key("enter")
	paged.run(paged.send(keyPress("enter")))
	if strings.Contains(paged.view(), "FINAL") {
		t.Fatal("error visible before paging")
	}
	interactionSelect(t, paged, 9)
	if strings.Contains(paged.view(), "FINAL") {
		t.Fatal("error tail visible before paging")
	}
	paged.key("pgdown")
	for i := 0; i < 50 && !strings.Contains(paged.view(), "FINAL"); i++ {
		paged.key("pgdown")
	}
	if !strings.Contains(paged.view(), "FINAL") {
		t.Fatal("error tail missing after paging")
	}
}
func TestInteractionPickerAndTinyBounds(t *testing.T) {
	s := &interactionService{}
	for i := range 25 {
		s.artists = append(s.artists, music.Artist{URI: fmt.Sprintf("spotify:artist:%022d", i), Name: fmt.Sprintf("choice %d", i)})
	}
	s.artists[22].Name = "Selected MIXED"
	d := interactionTracks(t, s)
	d.run(d.send(keyPress("a")))
	for range 22 {
		d.key("j")
	}
	if !strings.Contains(d.view(), "Selected MIXED") {
		t.Fatal("picker lost selected choice")
	}
	for _, size := range [][2]int{{0, 0}, {1, 4}, {3, 5}, {7, 3}, {8, 8}} {
		d.resize(size[0], size[1])
		_ = d.view()
		for _, line := range interactionLines(d) {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("%v: overflow %q", size, line)
			}
		}
	}
}
func TestInlineEditorShowsShortInputAndKeepsLongCursorVisible(t *testing.T) {
	d := interactionTracks(t, &interactionService{})
	d.key("s")
	for _, input := range []string{"MiXeD", "", strings.Repeat("東京🌙 ", 40) + "END"} {
		for _, r := range input {
			d.key(string(r))
		}
		view := d.view()
		if !strings.Contains(view, "▏") || !strings.Contains(view, "Enter") {
			t.Fatal("cursor or case-sensitive hint missing")
		}
		if input == "MiXeD" && !strings.Contains(view, "> MiXeD▏") {
			t.Fatal("short input truncated")
		}
		if strings.HasSuffix(input, "END") && !strings.Contains(view, "END▏") {
			t.Fatal("tail clipped")
		}
		interactionFooter(t, d, 80, 24)
		for range []rune(input) {
			d.key("backspace")
		}
	}
	d.key("esc")
	if !strings.Contains(d.view(), "Selected CASE") {
		t.Fatal("browser selection changed")
	}
}

type interactionArtworkService struct {
	driverService
	track  music.Track
	pixels []byte
}

func (s *interactionArtworkService) Get(ctx context.Context, k music.Kind, id string, q music.Query) (music.Result, error) {
	if k == music.ARTWORK && id == s.track.ImageURL {
		return music.Result{Value: music.Artwork{ID: id, PNG: s.pixels, Width: 2, Height: 2, PreparedVersion: 1}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	if k == music.TRACK && id == s.track.URI {
		asset := music.Artwork{ID: s.track.ImageURL, PNG: s.pixels, Width: 2, Height: 2, PreparedVersion: 1}
		return music.Result{Value: music.TrackDetails{Track: s.track}, Artwork: &music.ArtworkComponent{State: music.Ready, Asset: &asset}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	return s.driverService.Get(ctx, k, id, q)
}
func TestSmallInlinePanelKeepsHeaderArtworkAndPixelCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.Set(0, 0, color.RGBA{R: 80, G: 90, B: 130, A: 255})
		var pngData bytes.Buffer
		if err := png.Encode(&pngData, img); err != nil {
			t.Fatal(err)
		}
		track := music.Track{URI: "spotify:track:1234567890123456789012", Title: "Now CASE", ImageURL: "cover"}
		s := &interactionArtworkService{driverService: driverService{playback: music.Playback{Ready: true, Playing: true, Track: track}}, track: track, pixels: pngData.Bytes()}
		d := interactionDriver(t, s, ui.Options{})
		var out bytes.Buffer
		graphics := d.model.(*ui.Session).AttachGraphics(&out)
		d.pulse()
		synctest.Wait()
		d.pulse()
		d.model.View()
		graphics.WriteString("\x1b[?1049h")
		if !strings.Contains(out.String(), "a=t,") {
			t.Fatalf("header art not uploaded: %q", out.String())
		}
		out.Reset()
		d.key("s")
		d.key("V")
		d.has("Now CASE", "V▏")
		d.model.View()
		graphics.WriteString("search\n")
		if strings.Contains(out.String(), "a=t,") || strings.Contains(out.String(), "a=d,d=i") {
			t.Fatalf("editor hid or reuploaded header art: %q", out.String())
		}
		out.Reset()
		d.key("esc")
		d.model.View()
		graphics.WriteString("close\n")
		if strings.Contains(out.String(), "a=t,") || strings.Contains(out.String(), "a=d,d=i") {
			t.Fatalf("closing editor lost header pixels: %q", out.String())
		}
	})
}
func TestInlineHelpErrorPagingRestoresStartOnReopen(t *testing.T) {
	s := &menuStatusService{status: music.RequestStatus{HTTPStatus: 429}}
	d := interactionDriver(t, s, ui.Options{})
	interactionSelect(t, d, 9)
	initial := d.view()
	d.key("pgdown")
	d.key("esc")
	d.key("esc")
	interactionSelect(t, d, 9)
	if d.view() != initial {
		t.Fatal("error scroll not reset")
	}
	d.key("esc")
	d.key("esc")
	d.key("h")
	d.has("help")
	d.key("esc")
	if strings.Contains(d.view(), "PgUp/PgDown scroll") {
		t.Fatal("help did not close")
	}
}

func TestInteractionPanelWarningAndErrorColours(t *testing.T) {
	var styles []string
	for _, code := range []int{500, 429} {
		s := &driverService{playback: music.Playback{Ready: true}, collections: music.Collections{ArtistState: fmt.Sprintf("error: saved artists HTTP %d", code)}}
		d := interactionDriver(t, s, ui.Options{})
		d.key("tab")
		d.key("enter")
		raw := d.model.View().Content
		found := false
		for _, line := range strings.Split(raw, "\n") {
			if !strings.Contains(line, "saved collection error") {
				continue
			}
			prefix, _, _ := strings.Cut(line, "saved collection error")
			if !strings.Contains(prefix, "\x1b[") {
				t.Fatalf("HTTP %d title not coloured: %q", code, line)
			}
			styles = append(styles, prefix)
			found = true
			break
		}
		if !found {
			t.Fatalf("HTTP %d error title absent: %s", code, ansi.Strip(raw))
		}
	}
	if styles[0] == styles[1] {
		t.Fatalf("error and warning title colours identical: %q", styles[0])
	}
}
func TestMenuStableEntriesAndNavigation(t *testing.T) {
	d := interactionDriver(t, &driverService{}, ui.Options{})
	d.key("m")
	for i, label := range []string{"Connect playback", "Authorize saved library", "Refresh", "Mark playlist for weekly validation", "Open Spotify URI", "Lyrics source", "Lyrics earlier", "Lyrics later", "Reset lyrics delay", "Error details", "Search Spotify catalog"} {
		d.key("home")
		for range i {
			d.key("j")
		}
		if !strings.Contains(d.view(), label) || !strings.Contains(d.view(), fmt.Sprintf("%d/11", i+1)) {
			t.Fatalf("missing menu item %d %s", i, label)
		}
	}
	d.key("home")
	d.key("k")
	if !strings.Contains(d.view(), "1/11") {
		t.Fatal("home/up escaped bounds")
	}
	d.key("end")
	d.key("j")
	d.key("down")
	d.key("pgdown")
	if !strings.Contains(d.view(), "11/11") {
		t.Fatal("end/down escaped bounds")
	}
	d.key("home")
	d.key("pgdown")
	d.key("pgup")
	if !strings.Contains(d.view(), "1/11") {
		t.Fatal("page keys not bounded")
	}
	d.key("esc")
	d.key("m")
	if !strings.Contains(d.view(), "1/11") {
		t.Fatal("reopen did not reset index")
	}
}
func TestMenuDisabledSelectionDoesNothing(t *testing.T) {
	s := &driverService{}
	d := interactionDriver(t, s, ui.Options{Demo: true})
	for _, index := range []int{0, 1, 2, 3, 5, 6, 7, 8, 9} {
		d.key("m")
		d.key("home")
		for range index {
			d.key("j")
		}
		before := d.view()
		if !strings.Contains(before, "unavailable") {
			t.Fatalf("item %d lacks prerequisite", index)
		}
		d.key("enter")
		if d.view() != before {
			t.Fatalf("disabled item %d changed view", index)
		}
		d.key("esc")
	}
	if len(s.actions) != 0 || len(s.opens) != 0 {
		t.Fatal("disabled selection invoked service")
	}
}
func TestMenuChildPanelsAndPlaylistGuard(t *testing.T) {
	s := &interactionService{}
	d := interactionTracks(t, s)
	interactionSelect(t, d, 4)
	d.has("open spotify uri")
	d.key("esc")
	d.has("settings / actions")
	d.key("esc")
	interactionSelect(t, d, 3)
	if !strings.Contains(d.view(), "settings / actions") {
		t.Fatal("weekly guard did not retain menu")
	}
	s.details.Playlist.RefreshError = "HTTP 429"
	d.key("esc")
	d.run(interactionSelect(t, d, 2))
	d.key("esc")
	interactionSelect(t, d, 9)
	d.has("playlist refresh error", "429")
	d.key("esc")
	d.has("settings / actions")
}
func TestMenuWeeklyKeepsMenuOpen(t *testing.T) {
	s := &interactionService{}
	d := interactionTracks(t, s)
	cmd := interactionSelect(t, d, 3)
	if cmd == nil || !strings.Contains(d.view(), "settings / actions") {
		t.Fatal("weekly action did not schedule while retaining menu")
	}
	d.run(cmd)
	if len(s.actions) != 1 || s.actions[0].Kind != "weekly" || s.actions[0].Track.URI != s.details.Playlist.ID {
		t.Fatalf("weekly actions: %+v", s.actions)
	}
}
func TestInteractionUntrustedAuthURL(t *testing.T) {
	raw := "https://accounts.spotify.com/authorize?redirect_uri=" + url.QueryEscape("http://127.0.0.1:8989/callback") + "&state=" + strings.Repeat("a", 200)
	s := &callbackService{entered: make(chan struct{}, 1), finish: make(chan error, 1), url: raw}
	s.playback.Ready = true
	d := interactionDriver(t, s, ui.Options{})
	interactionSelect(t, d, 1)
	d.key("enter")
	select {
	case <-s.entered:
	case <-t.Context().Done():
		t.Fatal("auth worker did not enter")
	}
	waitAuthView(t, d, "callback: http://127.0.0.1:8989/callback")
	d.key("pgdown")
	d.has(strings.Repeat("a", 10))
	d.key("esc")
}
