package ui_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func TestNativeHeaderHasNoPlaceholderBand(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 24}, {200, 12}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				track := swapTrack(artworkTrackA, "Song", "fixture-cover")
				pixels := artPolicyFixturePNG(t)
				s := &idleArtworkService{idleService: &idleService{driverService: driverService{playback: music.Playback{Ready: true, Track: track}}}, track: track, pixels: pixels}
				d, out, g := idleArtworkFixture(t, s)
				d.resize(size[0], size[1])
				idlePulse(d)
				synctest.Wait()
				idlePulse(d)
				d.model.View()
				g.WriteString("\x1b[?1049h")
				if !strings.Contains(out.String(), "a=t,") || !strings.Contains(out.String(), "a=p,") {
					t.Fatalf("real header image was not loaded and placed: %q", out.String())
				}
				for _, overlay := range []string{"", "art"} {
					if overlay == "art" {
						d.key("f")
					}
					w, h := size[0], size[1]
					maxW, maxH := w/3, 5 // compact header has six rows, one reserved for progress
					x, y := 0, 0
					if overlay == "art" {
						maxW = (max(0, w-4)*88 + 50) / 100
						maxW = (maxW*88 + 50) / 100
						maxH = max(0, h-12)
						y = 4
					}
					cols := min(maxW, maxH*2)
					rows := min(maxH, cols/2)
					if overlay == "art" {
						x = (w - cols) / 2
					}
					lines := strings.Split(ansi.Strip(d.model.View().Content), "\n")
					for row := y; row < y+rows; row++ {
						if strings.Contains(string([]rune(lines[row])[x:x+cols]), "░") {
							t.Fatalf("placeholder inside native image at %v/%q row %d", size, overlay, row)
						}
					}
				}
				// The text-only session uses the same artwork provider, but no graphics output.
				textSession, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(textSession.Close)
				fallback := &driver{t: t, model: textSession}
				fallback.send(textSession.Init()().(tea.BatchMsg)[0]())
				fallback.resize(size[0], size[1])
				idlePulse(fallback)
				synctest.Wait()
				idlePulse(fallback)
				fallbackRows := strings.Split(ansi.Strip(fallback.model.View().Content), "\n")
				maxRows := min(6, max(1, size[1]-3)) - 1
				if logo := ui.ResponsiveASCIILogo(size[0], max(0, min(12, size[1]-8))-3); len(logo) != 0 {
					maxRows = len(logo) + 2
				}
				fittedCols := min(size[0]/3, maxRows*2)
				fittedRows := min(maxRows, max(1, fittedCols/2))
				found := false
				for row, line := range fallbackRows {
					cells := []rune(line)
					first, last := -1, -1
					for col, cell := range cells {
						if cell == '░' {
							if first < 0 {
								first = col
							}
							last = col
						}
					}
					if first < 0 {
						continue
					}
					found = true
					if row >= fittedRows || first != 0 || last >= fittedCols {
						t.Fatalf("fallback outside fitted header artwork: row %d, cells %d..%d", row, first, last)
					}
				}
				if !found {
					t.Fatal("prepared text fallback missing")
				}
			})
		})
	}
}
func TestNavigationKeepsHeaderAndNoPersistentKeys(t *testing.T) {
	f := &driverService{library: []music.Playlist{{ID: "a", Name: "one"}, {ID: "b", Name: "two"}}, playback: music.Playback{Ready: true, Playing: true, Track: music.Track{Title: "Current Song", Artist: "Current Artist"}}}
	d := newDriver(t, f, ui.Options{})
	before := strings.Split(d.model.View().Content, "\n")
	d.key("j")
	after := strings.Split(d.model.View().Content, "\n")
	if strings.Join(before[:min(6, len(before))], "\n") != strings.Join(after[:min(6, len(after))], "\n") {
		t.Fatal("navigation modified now-playing header")
	}
	for _, overlay := range []string{"", "art"} {
		if overlay == "art" {
			d.key("f")
		}
		view := d.view()
		for _, old := range []string{"j/k move", "q quit", "F4 / esc return", "audio analysis unavailable"} {
			if strings.Contains(view, old) {
				t.Fatalf("persistent UI clutter %q", old)
			}
		}
	}
}
func TestDeleteAndQuitKeyFocus(t *testing.T) {
	d := newDriver(t, &driverService{library: []music.Playlist{{ID: "p", Name: "P"}}}, ui.Options{})
	d.key("enter")
	d.key("esc")
	d.has("playlists")
	d.send(tea.KeyPressMsg{Code: 127})
	d.has("playlists")
	d.key("q")
	d.has("queue")
	for _, k := range []string{"ctrl+q", "ctrl+c"} {
		d.key("h")
		cmd := d.send(tea.KeyPressMsg{Text: k})
		if cmd == nil {
			t.Fatal("missing main-view quit")
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatal("main-view quit command incorrect")
		}
		d.key("esc")
	}
	d.key("s")
	for _, k := range []string{"q", "Q", "h"} {
		d.key(k)
	}
	d.has("qQh")
}
func TestRealSpectrumUsesHeightAndSilenceIsBlank(t *testing.T) {
	palette, ok := theme.ByName("ansi-bbs")
	if !ok {
		palette = theme.DarkDefault()
	}
	b := uv.NewScreenBuffer(8, 4)
	ui.DrawSpectrum(b, uv.Rect(0, 0, 8, 4), []float64{1, 0}, palette)
	lines := strings.Split(ansi.Strip(b.Render()), "\n")
	for _, line := range lines[:4] {
		if !strings.HasPrefix(line, "████") || strings.Contains(string([]rune(line)[4:]), "█") {
			t.Fatalf("bad vertical spectrum: %q", line)
		}
	}
	b = uv.NewScreenBuffer(8, 4)
	ui.DrawSpectrum(b, uv.Rect(0, 0, 8, 4), []float64{0, 0}, palette)
	if strings.TrimSpace(ansi.Strip(b.Render())) != "" {
		t.Fatal("silence generated bars")
	}
}
func TestOriginalLogoFitsOnlyInsideBounds(t *testing.T) {
	lines := strings.Split(originalLogo, "\n")
	width := 0
	for _, line := range lines {
		width = max(width, ansi.StringWidth(line))
	}
	palette, ok := theme.ByName("ansi-bbs")
	if !ok {
		palette = theme.DarkDefault()
	}
	for _, size := range [][2]int{{200, 30}, {width, len(lines) + 2}} {
		if got := ui.ResponsiveASCIILogo(size[0], size[1]-2); !equalLogoRows(got, lines) {
			t.Fatalf("%v did not select original logo: %q", size, got)
		}
		b := uv.NewScreenBuffer(size[0], size[1])
		ui.DrawSplash(b, size[0], size[1], palette)
		rows := strings.Split(ansi.Strip(b.Render()), "\n")
		assertOriginalLogoRows(t, rows[(size[1]-len(lines))/2:(size[1]-len(lines))/2+len(lines)], size[0])
	}
	for _, size := range [][2]int{{width - 1, len(lines) + 2}, {width, len(lines) + 1}, {40, 30}} {
		if got := ui.ResponsiveASCIILogo(size[0], size[1]-2); len(got) != 0 {
			t.Fatalf("%v unexpectedly fits logo", size)
		}
		b := uv.NewScreenBuffer(size[0], size[1])
		ui.DrawSplash(b, size[0], size[1], palette)
		view := ansi.Strip(b.Render())
		if !strings.Contains(view, "zarlamp") || strings.Contains(view, "#####") || strings.Contains(view, `/\\`) {
			t.Fatalf("%v did not use bounded lowercase identity: %s", size, view)
		}
	}
}

func equalLogoRows(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Fixed rows from the original shared wordmark, rather than its phonetic name.
const originalLogo = `_____________________________________________/\\\\\\_____________________________________________________
 ____________________________________________\////\\\_____________________________________________________
  _______________________________________________\/\\\_________________________________________/\\\\\\\\\__
   __/\\\\\\\\\\\__/\\\\\\\\\_____/\\/\\\\\\\_____\/\\\_____/\\\\\\\\\_______/\\\\\__/\\\\\____/\\\/////\\\_
    _\///////\\\/__\////////\\\___\/\\\/////\\\____\/\\\____\////////\\\____/\\\///\\\\\///\\\_\/\\\\\\\\\\__
     ______/\\\/______/\\\\\\\\\\__\/\\\___\///_____\/\\\______/\\\\\\\\\\__\/\\\_\//\\\__\/\\\_\/\\\//////___
      ____/\\\/_______/\\\/////\\\__\/\\\____________\/\\\_____/\\\/////\\\__\/\\\__\/\\\__\/\\\_\/\\\_________
       __/\\\\\\\\\\\_\//\\\\\\\\/\\_\/\\\__________/\\\\\\\\\_\//\\\\\\\\/\\_\/\\\__\/\\\__\/\\\_\/\\\_________
        _\///////////___\////////\//__\///__________\/////////___\////////\//__\///___\///___\///__\///__________`

func assertOriginalLogoRows(t *testing.T, rows []string, width int) {
	t.Helper()
	want := strings.Split(originalLogo, "\n")
	if len(rows) != len(want) {
		t.Fatalf("logo rows %d, want %d", len(rows), len(want))
	}
	logoWidth := 0
	for _, line := range want {
		logoWidth = max(logoWidth, ansi.StringWidth(line))
	}
	left := (width - logoWidth) / 2
	for i, line := range want {
		if ansi.StringWidth(rows[i]) != width || rows[i] != strings.Repeat(" ", left)+line+strings.Repeat(" ", width-left-len(line)) {
			t.Fatalf("original logo row %d changed or misplaced: %q", i, rows[i])
		}
	}
}

type noopRestoreService struct{ driverService }

func (*noopRestoreService) Restore(context.Context) error { return nil }

func TestLogoSplashIsBoundedAndDismissible(t *testing.T) {
	palette, ok := theme.ByName("ansi-bbs")
	if !ok {
		palette = theme.DarkDefault()
	}
	b := uv.NewScreenBuffer(200, 30)
	ui.DrawSplash(b, 200, 30, palette)
	assertOriginalLogoRows(t, strings.Split(ansi.Strip(b.Render()), "\n")[10:19], 200)
	b = uv.NewScreenBuffer(40, 30)
	ui.DrawSplash(b, 40, 30, palette)
	if !strings.Contains(ansi.Strip(b.Render()), "zarlamp") {
		t.Fatal("small splash missing identity")
	}

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), &noopRestoreService{}, ui.Options{DataDir: t.TempDir(), AutoUnlock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session}
	d.resize(40, 30)
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.send(batch[3]()) // actual restore completion, no special test state
	d.key("enter")
	d.has("playlists")
	if strings.Contains(d.view(), "session unlocked") {
		t.Fatal("no-op restore falsely claimed unlocked")
	}
}

type capturePlayService struct {
	driverService
	context []music.Track
}

func (f *capturePlayService) PlayEntity(_ context.Context, _ music.Kind, _ string, opts music.PlayOptions) (music.Playback, error) {
	f.context = nil
	for _, r := range opts.Context {
		f.context = append(f.context, music.Track{URI: r.ID})
	}
	return f.playback, nil
}
func TestUnsupportedRowsHiddenFromCachedViewsAndPlayback(t *testing.T) {
	original := []music.Track{{URI: "spotify:episode:one", Title: "Unavailable or unsupported playlist item"}, {URI: "spotify:track:one", Title: "Good Song", Album: "Good Album"}, {URI: "unavailable:2", Title: "Unavailable or unsupported playlist item"}}
	f := &capturePlayService{driverService: driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: original}}}}
	d := controlsDriver(t, f)
	batch, ok := d.model.Init()().(tea.BatchMsg)
	if !ok {
		t.Fatal("missing library load")
	}
	d.send(batch[0]())
	d.key("enter")
	if len(original) != 3 || original[0].Title == "Good Song" || strings.Contains(d.view(), "Unavailable or unsupported") {
		t.Fatalf("unsupported cached row visible or source mutated: %s", d.view())
	}
	d.key("enter")
	if len(f.context) != 1 || f.context[0].URI != "spotify:track:one" {
		t.Fatalf("unsupported row sent to playback: %+v", f.context)
	}
	d.key("s")
	d.key("G")
	d.key("enter")
	if strings.Contains(ansi.Strip(d.model.View().Content), "Unavailable or unsupported") {
		t.Fatal("cached search restored hidden rows")
	}
}
