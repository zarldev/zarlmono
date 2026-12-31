package ui_test

import (
	"strings"
	"testing"
)

// The native host can publish accessibility between the input callback and
// the next layout pass. Inspect that frame as well as the settled view.
func TestBatchAccessibilityAcrossSessions(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, &batchFixture{}))
	s.click("skip")
	s.click("inspect-plan")
	s.click("new")
	s.click("draft")
	s.v.UI.TextInput("inspect files")
	s.frames(2)
	s.click("send")
	s.wait()
	u := s.v.UI
	if !u.Visible("activity-calls") {
		t.Fatal("fixture did not publish a batch", s.accessible())
	}
	b, _ := u.Bounds("activity-calls")
	u.PointerDown(b.X+12, b.Y+64)
	u.PointerUp(b.X+12, b.Y+64)
	s.frames(2)
	pinned := s.text("inspect-heading")
	if !strings.HasPrefix(pinned, "read") || !u.Visible("activity-parent") {
		t.Fatal("expected a pinned child", pinned)
	}

	sessions, _ := u.Bounds("sessions")
	for _, hide := range []bool{false, true} {
		if hide {
			s.click("hide-inspector")
		}
		x, y := sessions.X+14, sessions.Y+18
		u.PointerDown(x, y)
		u.AccessibilityTree()
		u.PointerUp(x, y)
		u.AccessibilityTree()
		s.frames(2)
		if hide {
			s.click("inspector-toggle")
		}
		if got := s.accessible(); u.Visible("activity-calls") || strings.Contains(got, "Alpha.txt") || strings.Contains(got, "Beta.txt") || !u.Visible("plan-focus") {
			t.Fatal("old batch visible in empty plan session", got)
		}
		u.PointerDown(x, y+56)
		u.AccessibilityTree()
		u.PointerUp(x, y+56)
		u.AccessibilityTree()
		s.frames(2)
		if !u.Visible("activity-calls") || s.text("inspect-heading") != pinned {
			t.Fatal("returning lost the pinned child", s.accessible())
		}
	}
}
