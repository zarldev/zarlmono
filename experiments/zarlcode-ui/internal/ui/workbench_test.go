package ui_test

import (
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

func TestWorkbench(t *testing.T) {
	now := time.Unix(123, 0)
	v, err := ui.NewView(2500, 1000, false, "", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	u := v.UI
	t.Cleanup(u.Close)
	r, err := f.NewRenderer(1280, 830, 1, v.Theme)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	u.MeasureWidget = r.MeasureWidget
	width := 1280
	frame := func() {
		t.Helper()
		now = now.Add(40 * time.Millisecond)
		if err := v.Layout(width, 830); err != nil {
			t.Fatal(err)
		}
		v.Update()
		u.Flush()
		u.Update(now.Sub(time.Unix(123, 0)))
		if err := u.Layout(f.Rect{W: float64(width), H: 830}); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	frame()
	find := func(id string) f.WidgetInfo {
		for _, w := range u.Inspect() {
			if w.ID == id {
				return w
			}
		}
		t.Helper()
		for _, w := range u.Inspect() {
			if w.Text == id {
				return w
			}
		}
		t.Fatalf("missing widget %q", id)
		return f.WidgetInfo{}
	}
	click := func(name string) {
		t.Helper()
		b, ok := u.Bounds(find(name).ID)
		if !ok || b.W == 0 || b.H == 0 {
			t.Fatalf("missing bounds for %q: %v", name, b)
		}
		x, y := b.X+b.W/2, b.Y+b.H/2
		u.PointerDown(x, y)
		u.PointerUp(x, y)
		frame()
		frame()
	}
	for _, id := range []string{"activity", "detail", "draft", "toggle"} {
		b, ok := u.Bounds(id)
		t.Log(id, b)
		if !ok || b.W < 40 || b.H < 20 || b.Y+b.H > 831 {
			t.Fatalf("bad bounds for %s", id)
		}
	}
	click("toggle")
	for range 12 {
		frame()
	}
	if find("toggle").Text != "pause" {
		t.Fatal("play did not start", find("toggle").Text, find("totals").Text)
	}
	if find("live").Text != "live" {
		t.Fatal("unexpectedly left follow mode", find("live").Text)
	}
	click("inspect first failure")
	if find("live").Text == "live" {
		t.Fatal("selection did not pin")
	}
	click("diff")
	if !strings.Contains(find("heading").Text, "failed") {
		t.Fatal("expected failed tool")
	}
	pinned := find("heading").Text
	if !u.FocusWidget("draft") {
		t.Fatal("cannot focus draft")
	}
	u.TextInput("inspect that change")
	for range 100 {
		frame()
	}
	if u.Focused() != "draft" || find("draft").Text != "inspect that change" {
		t.Fatalf("lost draft: %q %q", u.Focused(), find("draft").Text)
	}
	if find("heading").Text != pinned || !strings.Contains(find("live").Text, "+") {
		t.Fatal("lost pinned selection")
	}
	click("toggle")
	frozen := find("totals").Text
	for range 8 {
		frame()
	}
	if frozen != find("totals").Text {
		t.Fatal("did not pause")
	}
	click("collapse")
	click("expand")
	click("live")
	click("toggle")
	u.KeyDown(f.KeyEscape, false)
	frame()
	frame()
	if find("toggle").Text != "restart" {
		t.Fatal("escape did not stop")
	}
	click("reset")
	if find("toggle").Text != "play" {
		t.Fatal("reset did not return to ready")
	}
	split, _ := u.Bounds("activity")
	click("hide")
	full, _ := u.Bounds("activity")
	if u.Visible("detail") || full.W <= split.W || find("switch-pane").Text != "show inspector" {
		t.Fatal("hiding the inspector should reclaim its width")
	}
	click("activity")
	if u.Visible("detail") || find("live").Text == "live" {
		t.Fatal("selecting an activity should pin it without reopening the inspector")
	}
	selected := find("heading").Text
	width = 720
	frame()
	frame()
	if u.Visible("detail") || !u.Visible("activity") {
		t.Fatal("narrow view should start in activity")
	}
	click("switch-pane")
	if !u.Visible("detail") || u.Visible("activity") {
		t.Fatal("inspector did not open")
	}
	click("back to activity")
	if !u.Visible("activity") {
		t.Fatal("lost activity")
	}
	width = 1280
	frame()
	frame()
	if u.Visible("detail") {
		t.Fatal("resizing lost the hidden inspector preference")
	}
	click("show inspector")
	if !u.Visible("detail") || find("heading").Text != selected {
		t.Fatal("inspector did not restore the selected call")
	}
	click("live")
	click("toggle")
	for range 1005 {
		frame()
	}
	if !strings.Contains(find("totals").Text, "1000/1000") || find("toggle").Text != "replay" {
		t.Fatal("incomplete playback", find("totals").Text)
	}
}
