package ui_test

import (
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

func TestSessionIdleUpdates(t *testing.T) {
	isolateReliabilityConfig(t)
	model := interactiveStreams{requests: make(chan liveRequest, 1)}
	s := openScreen(t, sessionLaunch(t, model))
	s.click("skip")
	assertSessionIdle(t, s)

	const reply = "Completed the idle-view fixture."
	turn := model.start(t, s, "Run one turn before going idle")
	if s.v.NextUpdate() < 0 {
		t.Fatal("active provider did not schedule an update")
	}
	turn.output <- reply
	close(turn.output)
	s.wait()
	if s.text("state") != "ready" || !strings.Contains(s.accessible(), reply) {
		t.Fatal("fixture did not reach a completed conversation:", s.accessible())
	}
	assertSessionIdle(t, s)
}

func assertSessionIdle(t *testing.T, s *screen) {
	t.Helper()
	s.v.UI.Blur()
	s.wait()
	before := s.accessible()
	for i := range 32 {
		if s.v.Update() {
			t.Fatalf("idle update %d requested a redraw", i)
		}
		if next := s.v.NextUpdate(); next >= 0 {
			t.Fatalf("idle update %d scheduled a wakeup in %s", i, next)
		}
		s.frames(1)
	}
	if after := s.accessible(); after != before {
		t.Fatalf("idle updates changed the accessibility tree\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// BenchmarkIdleView measures polling an already laid-out session view. Idle
// hosts skip layout and drawing; those operations are not part of this sample.
func BenchmarkIdleView(b *testing.B) {
	isolateReliabilityConfig(b)
	view, err := ui.NewSessions(session.Launch{Root: b.TempDir()}, session.Luna, "")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(view.UI.Close)
	b.Cleanup(view.Close)
	if err := view.Layout(1280, 830); err != nil {
		b.Fatal(err)
	}
	viewport := f.Rect{W: 1280, H: 830}
	for i := range 8 {
		view.Update()
		view.UI.Flush()
		view.UI.Update(time.Duration(i) * time.Second / 60)
		if err := view.UI.Layout(viewport); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if view.Update() {
			b.Fatal("idle view requested a redraw")
		}
		if next := view.NextUpdate(); next >= 0 {
			b.Fatalf("idle view scheduled a wakeup in %s", next)
		}
	}
}

func isolateReliabilityConfig(tb testing.TB) {
	tb.Helper()
	config := tb.TempDir()
	tb.Setenv("XDG_CONFIG_HOME", config)
	tb.Setenv("HOME", config)
	tb.Setenv("AppData", config)
}
