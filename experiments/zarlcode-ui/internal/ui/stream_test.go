package ui_test

import (
	"strings"
	"testing"
	"time"
)

func TestStreamingStableTail(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 1)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	u := s.v.UI
	r := p.start(t, s, "keep the live line still")
	// Use the same scroll physics tick as the native window. A full viewport
	// exposes an extra blank row as a visible jump in the previous line.
	step := func() { u.StepScroll(1.0 / 60) }
	offset := func() float64 {
		t.Helper()
		state, err := u.ScrollState("conversation")
		if err != nil {
			t.Fatal(err)
		}
		return state.Offset.Y
	}
	r.output <- strings.Repeat("Fixed line  \n", 42) + "Last line"
	waitForFrame(t, s, func() bool {
		step()
		return strings.Contains(s.accessible(), "Last line") && !u.Scrolling()
	})
	// Let the reveal catch up with the blocked provider before appending.
	finish := time.Now().Add(100 * time.Millisecond)
	waitForFrame(t, s, func() bool { step(); return time.Now().After(finish) && !u.Scrolling() })
	y := offset()
	if y <= 0 {
		t.Fatal("fixture did not fill the viewport")
	}
	r.output <- " grows without moving"
	waitForFrame(t, s, func() bool {
		step()
		if got := offset(); got != y {
			t.Fatalf("same-line update moved the viewport from %v to %v", y, got)
		}
		return strings.Contains(s.accessible(), "Last line grows without moving")
	})
	// A real line break should ease down one row instead of snapping.
	r.output <- "  \nOne more line"
	waitForFrame(t, s, func() bool { return u.Scrolling() || offset() != y })
	step()
	if got := offset(); got <= y || got >= y+24 {
		t.Fatalf("expected an intermediate scroll position, got %v from %v", got, y)
	}
	waitForFrame(t, s, func() bool { step(); return !u.Scrolling() && strings.Contains(s.accessible(), "One more line") })
	if got := offset(); got != y+24 {
		t.Fatalf("line break moved viewport from %v to %v", y, got)
	}
	y = offset()
	// Scroll back by less than one row. A partially visible last row must not
	// be interpreted as permission to pull the reader back to the bottom.
	if err := u.ScrollTo("conversation", 0, y-12); err != nil {
		t.Fatal(err)
	}
	r.output <- "  \nNext line."
	close(r.output)
	s.wait()
	for range 90 {
		step()
	}
	if got := offset(); got != y-12 {
		t.Fatalf("settlement overrode scrollback: %v, want %v", got, y-12)
	}
	if !u.Visible("jump-latest") {
		t.Fatal("no catch-up control for unread output after settlement")
	}
	s.click("jump-latest")
	if !u.Scrolling() {
		t.Fatal("short catch-up should ease rather than snap")
	}
	waitForFrame(t, s, func() bool { step(); return !u.Scrolling() })
	if offset() <= y || u.Visible("jump-latest") {
		t.Fatal("catch-up left unread output")
	}
}

func TestLatestRespectsReducedMotion(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 1)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	u := s.v.UI
	u.ReducedMotion = true
	r := p.start(t, s, "read while streaming")
	r.output <- strings.Repeat("line  \n", 42) + "visible"
	waitForFrame(t, s, func() bool { return strings.Contains(s.accessible(), "visible") })
	state, err := u.ScrollState("conversation")
	if err != nil || state.Offset.Y < 24 || u.Visible("jump-latest") {
		t.Fatalf("unexpected initial tail position: %+v, %v", state, err)
	}
	if err := u.ScrollTo("conversation", 0, state.Offset.Y-24); err != nil {
		t.Fatal(err)
	}
	r.output <- "  \nnew line"
	waitForFrame(t, s, func() bool { return u.Visible("jump-latest") && strings.Contains(s.accessible(), "new line") })
	s.click("jump-latest")
	after, err := u.ScrollState("conversation")
	if err != nil || after.Offset.Y <= state.Offset.Y || after.Active || u.Visible("jump-latest") {
		t.Fatalf("expected an immediate jump: %+v, %v", after, err)
	}
	close(r.output)
	s.wait()
}

func TestJumpToBottomAfterTurn(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 1)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	u := s.v.UI
	u.ReducedMotion = true
	r := p.start(t, s, "review a finished reply")
	r.output <- strings.Repeat("Review line  \n", 80) + "End of reply"
	close(r.output)
	s.wait()
	for _, pane := range []string{"", "inspector-toggle", "sidebar-toggle"} {
		if pane != "" {
			s.click(pane)
			s.wait()
		}
		if u.Visible("jump-latest") {
			t.Fatal("arrow visible at the bottom")
		}
		before, _ := u.Bounds("conversation")
		if err := u.ScrollTo("conversation", 0, 0); err != nil {
			t.Fatal(err)
		}
		s.frames(3)
		chat, _ := u.Bounds("conversation")
		arrow, ok := u.Bounds("jump-latest")
		right, bottom := chat.X+chat.W-arrow.X-arrow.W, chat.Y+chat.H-arrow.Y-arrow.H
		if !ok || !u.Visible("jump-latest") || chat != before || right < 8 || right > 20 || bottom < 0 || bottom > 16 {
			t.Fatalf("after %q: arrow %v not beside scrollbar in %v (was %v)", pane, arrow, chat, before)
		}
		s.click("jump-latest")
		if u.Visible("jump-latest") || !strings.Contains(s.accessible(), "End of reply") {
			t.Fatal("arrow did not return to the last line")
		}
	}
}
