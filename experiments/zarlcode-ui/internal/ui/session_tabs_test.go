package ui_test

import (
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

func TestReorderSidebarSessions(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	u := s.v.UI
	for i, draft := range []string{"first", "second", "third"} {
		if i != 0 {
			s.click("new")
		}
		s.click("draft")
		u.TextInput(draft)
		s.frames(2)
	}
	b, _ := u.Bounds("sessions")
	x := b.X + 16
	y := func(i int) float64 { return b.Y + float64(i*56) + 20 }
	selectRow := func(row int, want string) {
		t.Helper()
		u.PointerDown(x, y(row))
		u.PointerUp(x, y(row))
		s.frames(3)
		if got := s.text("draft"); got != want {
			t.Fatalf("row %d: got %q, want %q", row, got, want)
		}
	}
	s.click("reorder-sessions")
	u.PointerDown(x, y(0))
	u.PointerMove(x, y(2))
	s.frames(2)
	s.capture("sidebar-reorder")
	u.PointerUp(x, y(2))
	s.frames(3)
	if got := s.text("draft"); got != "third" {
		t.Fatalf("background drag switched the active session to %q", got)
	}
	u.PointerDown(x, y(2))
	u.PointerMove(x, y(0))
	u.PointerUp(b.X+b.W+20, y(0))
	s.frames(2)
	s.click("reorder-sessions")
	selectRow(0, "second")
	selectRow(1, "third")
	selectRow(2, "first")
	s.click("reorder-sessions")
	pressCommandKey(t, s, f.KeyUp, f.Modifiers{})
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	selectRow(2, "third")
	selectRow(1, "first")
	s.click("close-session")
	s.click("close-confirm")
	selectRow(0, "second")
	selectRow(1, "third")
}

func TestCloseSidebarSession(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	u := s.v.UI
	draft := func(text string) { s.click("draft"); u.TextInput(text); s.frames(2) }
	draft("keep first")
	s.click("new")
	draft("discard middle")
	s.click("new")
	draft("keep last")
	selectRow := func(row int) {
		t.Helper()
		b, _ := u.Bounds("sessions")
		x, y := b.X+16, b.Y+float64(row*56)+15
		u.PointerDown(x, y)
		u.PointerUp(x, y)
		s.frames(2)
	}
	selectRow(1)
	s.click("close-session")
	s.click("close-cancel")
	if s.text("draft") != "discard middle" || s.text("session-count") != "03" {
		t.Fatal("cancel changed sessions", s.accessible())
	}
	pressCommandKey(t, s, f.KeyW, f.Modifiers{Control: true})
	s.click("close-confirm")
	if got := s.text("draft"); got != "keep last" || s.text("session-count") != "02" {
		t.Fatalf("expected next draft after close, got %q", got)
	}
	selectRow(0)
	if got := s.text("draft"); got != "keep first" {
		t.Fatalf("first session changed: %q", got)
	}
	s.click("commands")
	state, err := u.CommandState("actions")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range state.VisibleIDs {
		if id == "session:1" {
			t.Fatal("closed tab still in palette")
		}
	}
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	selectRow(1)
	if got := s.text("draft"); got != "keep last" {
		t.Fatalf("wrong sidebar mapping: %q", got)
	}
}

func TestCloseAndResumeSavedSession(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, runFixture{}))
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("Remember my task")
	s.frames(2)
	s.click("send")
	s.wait()
	s.click("close-session")
	if got := s.accessible(); strings.Contains(got, "Remember my task") || s.text("session-count") != "01" {
		t.Fatal("last session not replaced with empty composer", got)
	}
	s.click("home")
	s.click("recent")
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "Remember my task") || !strings.Contains(got, "The run is complete") || s.text("session-count") != "01" {
		t.Fatal("close lost saved history", got)
	}
}

func TestCloseWhileSiblingRunning(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 1)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	s.click("new")
	r := p.start(t, s, "keep running")
	s.click("close-session")
	if !strings.Contains(s.text("state"), "Stop this turn") || !s.v.UI.Visible("stop") {
		t.Fatal("running turn not protected", s.accessible())
	}
	s.click("sessions") // Close the first tab while the second is running.
	s.click("close-session")
	if !s.v.UI.Visible("stop") || s.text("session-count") != "01" {
		t.Fatal("wrong survivor", s.accessible())
	}
	r.output <- "reply for the surviving session"
	close(r.output)
	s.wait()
	if !strings.Contains(s.accessible(), "reply for the surviving session") {
		t.Fatal("lost in-flight reply")
	}
}
