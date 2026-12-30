package ui_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestReturnToDetachedConversation(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 2)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	u := s.v.UI
	u.ReducedMotion = true
	r := p.start(t, s, "First reader")
	var reply strings.Builder
	for i := range 60 {
		fmt.Fprintf(&reply, "Evidence line %02d  \n", i)
	}
	r.output <- reply.String() + "currently at the tail"
	waitForFrame(t, s, func() bool { return strings.Contains(s.accessible(), "currently at the tail") })
	const y = 127.0
	if err := u.ScrollTo("conversation", 0, y); err != nil {
		t.Fatal(err)
	}
	s.frames(2)
	row := visibleToolRow(t, s, "conversation", "Evidence line 06")
	u.PointerDown(row.X+16, row.Y+10)
	u.PointerMove(row.X+215, row.Y+10)
	u.PointerUp(row.X+215, row.Y+10)
	s.frames(2)
	if !u.Visible("copy-selection") {
		t.Fatal("expected text selection")
	}
	if before, err := u.ScrollState("conversation"); err != nil || before.Offset.Y != y {
		t.Fatalf("selection shifted the fixture before switching: %v, %v", before, err)
	}
	s.click("new")
	if u.Visible("copy-selection") || u.Visible("jump-latest") {
		t.Fatal("reader state leaked into new session")
	}
	r.output <- "  \nnew background output"
	close(r.output)
	s.wait()
	clickNamedRow(t, s, "First reader, completed")
	check := func() {
		t.Helper()
		state, err := u.ScrollState("conversation")
		if err != nil || state.Offset.Y != y || !u.Visible("jump-latest") || !u.Visible("copy-selection") {
			t.Fatalf("reader not restored: y=%v, latest=%t, selection=%t, err=%v", state.Offset.Y, u.Visible("jump-latest"), u.Visible("copy-selection"), err)
		}
	}
	check()
	if u.Focused() != "conversation" {
		t.Fatalf("returned to %q instead of transcript", u.Focused())
	}
	s.click("sidebar-toggle")
	s.wait()
	check()
	clip := new(testClipboard)
	u.Clipboard = clip
	s.click("copy-selection")
	if !strings.Contains(clip.text, "Evidence line 06") {
		t.Fatalf("wrong restored selection: %q", clip.text)
	}
	s.click("jump-latest")
	if !strings.Contains(s.accessible(), "new background output") || u.Visible("jump-latest") {
		t.Fatal("catch-up did not return to the latest output")
	}
}
