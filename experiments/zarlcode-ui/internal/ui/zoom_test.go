package ui_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

func TestDesktopZoom(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, sessionModel{}))
	u := s.v.UI
	s.click("start-prompt")
	u.TextInput("keep my draft")
	s.frames(2)
	check := func(factor float64) {
		t.Helper()
		u.DrawViewport(s.r, f.Rect{W: 1280, H: 830})
		if math.Abs(u.TextScale()-factor) > .001 || math.Abs(s.r.TextScale()-factor) > .001 {
			t.Fatalf("wanted native scale %.2f, layout %.2f, renderer %.2f", factor, u.TextScale(), s.r.TextScale())
		}
		prompt, _ := u.Bounds("start-prompt")
		page, _ := u.Bounds("start-page")
		if math.Abs(prompt.H-52*factor) > 1 || math.Abs(page.W-1280) > 1 || math.Abs(page.H-830) > 1 {
			t.Fatalf("scale %v: prompt %v, page %v", factor, prompt, page)
		}
		// A scaled bounding box alone can pass even if the frame is blank.
		button, _ := u.Bounds("start-new")
		pixels := s.r.Image()
		if button.W < 20 || button.H < 12 || button.X+button.W > page.W || button.Y+button.H > 830 ||
			pixels.RGBAAt(int(button.X+8), int(button.Y+6)) == pixels.RGBAAt(2, 2) {
			s.capture("zoom-missing-button")
			t.Fatalf("scale %v: new session action not painted at %v", factor, button)
		}
		if s.text("start-prompt") != "keep my draft" {
			t.Fatal("zoom lost draft")
		}
	}
	pressCommandKey(t, s, f.KeyEqual, f.Modifiers{Control: true, Shift: true})
	check(1.1)
	s.click("start-settings")
	s.click("category-9")
	if s.text("zoom-value") != "110%" {
		t.Fatal("missing scale in desktop settings", s.accessible())
	}
	s.click("zoom-in")
	if s.text("zoom-value") != "120%" {
		t.Fatal("scaled control missed click", s.accessible())
	}
	s.click("zoom-out")
	s.click("zoom-reset")
	s.click("settings-back")
	check(1)
	for _, factor := range []float64{.9, .8, .8} {
		pressCommandKey(t, s, f.KeyMinus, f.Modifiers{Meta: true})
		check(factor)
	}
	for _, factor := range []float64{.9, 1, 1.1, 1.2, 1.3, 1.4, 1.5, 1.5} {
		pressCommandKey(t, s, f.KeyEqual, f.Modifiers{Control: true})
		check(factor)
	}
	if err := s.v.Layout(640, 540); err != nil {
		t.Fatal(err)
	}
	s.v.Update()
	u.Flush()
	u.Update(s.elapsed)
	if err := u.Layout(f.Rect{W: 640, H: 540}); err != nil {
		t.Fatal(err)
	}
	u.DrawViewport(s.r, f.Rect{W: 640, H: 540})
	if b, _ := u.Bounds("start-new"); b.X+b.W > 640 || b.Y+b.H > 540 {
		t.Fatalf("new session offscreen when tiled: %v", b)
	}
	s.frames(3)
	check(1.5)
	pressCommandKey(t, s, f.Key0, f.Modifiers{Control: true})
	check(1)
}

func TestZoomedSidebarDrag(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	u := s.v.UI
	pressCommandKey(t, s, f.KeyMinus, f.Modifiers{Control: true})
	pressCommandKey(t, s, f.KeyMinus, f.Modifiers{Control: true})
	before := resizeBounds(t, u, "sidebar-divider")
	x, y := before.X+before.W/2, before.Y+before.H/2
	u.PointerDown(x, y)
	u.PointerMove(x+32, y)
	u.PointerUp(x+32, y)
	s.frames(3)
	after := resizeBounds(t, u, "sidebar-divider")
	if delta := after.X - before.X; math.Abs(delta-32) > 1 {
		t.Fatalf("divider moved %g pixels on a 32 pixel drag", delta)
	}
	s.click("new")
	if got := s.text("session-count"); got != "02" {
		t.Fatalf("scaled toolbar click missed, count %q", got)
	}
}

func TestDesktopZoomPersists(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "APPDATA"} {
		t.Setenv(key, home)
	}
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(config, "zarlcode-desktop", "ui-scale")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	launch := session.Launch{Root: t.TempDir()}
	for _, want := range []float64{1, 1.1} {
		v, err := ui.OpenDesktop(launch, "", false)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer v.UI.Close()
			defer v.Close()
			if err := v.Layout(1280, 830); err != nil {
				t.Fatal(err)
			}
			v.UI.Flush()
			if err := v.UI.Layout(f.Rect{W: 1280, H: 830}); err != nil {
				t.Fatal(err)
			}
			if b, _ := v.UI.Bounds("start-prompt"); math.Abs(b.H-52*want) > 1 {
				t.Fatalf("loaded prompt %v at scale %v", b, want)
			}
			if want == 1 {
				if err := v.UI.KeyDownWithModifiers(f.KeyEqual, f.Modifiers{Control: true}); err != nil {
					t.Fatal(err)
				}
			}
		}()
	}
}
