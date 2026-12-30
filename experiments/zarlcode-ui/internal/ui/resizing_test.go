package ui_test

import (
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

func TestPaneResizing(t *testing.T) {
	for _, tc := range []struct {
		name, pane, divider, toggle, label string
		delta                              float64
		key                                f.Key
	}{
		{"sidebar", "sidebar", "sidebar-divider", "sidebar-toggle", "Resize sessions sidebar", 48, f.KeyRight},
		{"inspector", "inspector", "inspector-divider", "inspector-toggle", "Resize inspector", -48, f.KeyLeft},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openScreen(t, session.Launch{Root: t.TempDir()})
			u := s.v.UI
			checkResizeHandle(t, u, tc.divider, tc.label)
			before := resizeBounds(t, u, tc.pane).W
			b := resizeBounds(t, u, tc.divider)
			x, y := b.X+b.W/2, b.Y+b.H/2
			u.PointerMove(x, y)
			if got := u.Cursor(); got != f.CursorEWResize {
				t.Fatalf("cursor over %s = %v; want east-west resize", tc.divider, got)
			}
			u.PointerDown(x, y)
			u.PointerMove(x+tc.delta/2, y)
			if !u.Flush() {
				t.Fatal("drag did not request a host layout pass")
			}
			layoutResizeScreen(t, s, 1280, false)
			assertResizeWidth(t, u, tc.pane, before+24)
			u.PointerMove(x+tc.delta, y)
			u.PointerUp(x+tc.delta, y)
			layoutResizeScreen(t, s, 1280, false)
			assertResizeWidth(t, u, tc.pane, before+48)

			if !u.FocusWidget(tc.divider) {
				t.Fatalf("cannot focus %s for keyboard resizing", tc.divider)
			}
			u.KeyDown(tc.key, false)
			layoutResizeScreen(t, s, 1280, false)
			resized := before + 64
			assertResizeWidth(t, u, tc.pane, resized)

			b = resizeBounds(t, u, tc.divider)
			x, y = b.X+b.W/2, b.Y+b.H/2
			u.PointerDown(x, y)
			u.PointerMove(x+tc.delta, y)
			u.KeyDown(f.KeyEscape, false)
			u.PointerUp(x+tc.delta, y)
			layoutResizeScreen(t, s, 1280, false)
			assertResizeWidth(t, u, tc.pane, resized)

			chatWidth := resizeBounds(t, u, "draft").W
			s.click(tc.toggle)
			if u.Visible(tc.divider) || u.FocusWidget(tc.divider) {
				t.Fatalf("hidden %s divider remains available", tc.pane)
			}
			partial := resizeBounds(t, u, "draft").W
			if partial <= chatWidth+8 || partial >= chatWidth+resized+8 {
				t.Fatalf("%s did not slide through an intermediate width: %g -> %g", tc.pane, chatWidth, partial)
			}
			// Reverse an in-flight close. The original preference must survive.
			s.click(tc.toggle)
			s.wait()
			assertResizeWidth(t, u, "draft", chatWidth)
			assertResizeWidth(t, u, tc.pane, resized)
		})
	}
}

func TestPaneWidthsSurviveExpandedAndNarrowLayouts(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	u := s.v.UI
	for _, divider := range []struct {
		id  string
		key f.Key
	}{{"sidebar-divider", f.KeyRight}, {"inspector-divider", f.KeyLeft}} {
		if !u.FocusWidget(divider.id) {
			t.Fatalf("cannot focus %s", divider.id)
		}
		u.KeyDown(divider.key, true)
		layoutResizeScreen(t, s, 1280, false)
	}
	sidebar := resizeBounds(t, u, "sidebar").W
	inspector := resizeBounds(t, u, "inspector").W

	layoutResizeScreen(t, s, 1060, true)
	if got := resizeBounds(t, u, "inspector").W; got >= inspector {
		t.Fatalf("inspector did not clamp: width %g, preference %g", got, inspector)
	}
	if got := resizeBounds(t, u, "draft").W; got < 300 {
		t.Fatalf("clamped inspector did not leave room for chat: draft width %g", got)
	}
	layoutResizeScreen(t, s, 1280, true)
	assertResizeWidth(t, u, "sidebar", sidebar)
	assertResizeWidth(t, u, "inspector", inspector)

	s.click("expand-inspector")
	intermediate := resizeBounds(t, u, "inspector").W
	s.wait()
	wide := resizeBounds(t, u, "inspector").W
	if intermediate <= inspector || intermediate >= wide {
		t.Fatalf("expansion should interpolate: %g -> %g -> %g", inspector, intermediate, wide)
	}
	if wide <= inspector || u.Visible("sidebar-divider") {
		t.Fatalf("inspector did not expand correctly: normal %g, expanded %g, sidebar handle visible %v", inspector, wide, u.Visible("sidebar-divider"))
	}
	if !u.FocusWidget("inspector-divider") {
		t.Fatal("cannot resize expanded inspector")
	}
	u.KeyDown(f.KeyLeft, false)
	layoutResizeScreen(t, s, 1280, false)
	wide += 16
	assertResizeWidth(t, u, "inspector", wide)

	layoutResizeScreen(t, s, 760, true)
	if u.Visible("sidebar-divider") || u.Visible("inspector-divider") {
		t.Fatal("divider visible in compact layout")
	}
	b := resizeBounds(t, u, "inspector-toggle")
	u.PointerDown(b.X+b.W/2, b.Y+b.H/2)
	u.PointerUp(b.X+b.W/2, b.Y+b.H/2)
	layoutResizeScreen(t, s, 760, false)
	assertResizeWidth(t, u, "inspector", 760)
	if u.Visible("inspector-divider") || u.Visible("draft") {
		t.Fatal("narrow inspector left chat or its divider visible")
	}
	layoutResizeScreen(t, s, 1280, true)
	assertResizeWidth(t, u, "inspector", wide)

	s.click("expand-inspector")
	s.wait()
	assertResizeWidth(t, u, "sidebar", sidebar)
	assertResizeWidth(t, u, "inspector", inspector)
	u.ReducedMotion = true
	s.click("expand-inspector")
	assertResizeWidth(t, u, "inspector", wide)
}

func checkResizeHandle(t *testing.T, u *f.UI, id, name string) {
	t.Helper()
	for _, node := range u.AccessibilityTree() {
		if node.WidgetID == id {
			if node.Role != f.AccessibilitySeparator || node.Name != name || node.Description == "" {
				t.Fatalf("inaccessible resize handle %s: role %q, label %q, description %q", id, node.Role, node.Name, node.Description)
			}
			return
		}
	}
	t.Fatalf("missing accessibility node for %s", id)
}

func resizeBounds(t *testing.T, u *f.UI, id string) f.Rect {
	t.Helper()
	b, ok := u.Bounds(id)
	if !ok || !u.Visible(id) || b.W <= 0 || b.H <= 0 {
		t.Fatalf("missing resize surface %s: %v", id, b)
	}
	return b
}

func assertResizeWidth(t *testing.T, u *f.UI, id string, want float64) {
	t.Helper()
	if got := resizeBounds(t, u, id).W; got != want {
		t.Fatalf("%s width = %g; want %g", id, got, want)
	}
}

func layoutResizeScreen(t *testing.T, s *screen, width int, viewportChanged bool) {
	t.Helper()
	if viewportChanged {
		if err := s.v.Layout(width, 830); err != nil {
			t.Fatal(err)
		}
	}
	u := s.v.UI
	u.Flush()
	u.Update(s.elapsed)
	if err := u.Layout(f.Rect{W: float64(width), H: 830}); err != nil {
		t.Fatal(err)
	}
}
