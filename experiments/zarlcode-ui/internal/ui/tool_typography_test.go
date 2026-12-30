package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestToolCompletionWave(t *testing.T) {
	launch := sessionLaunch(t, &batchFixture{})
	for _, file := range []string{"Alpha.txt", "Beta.txt"} {
		if err := os.WriteFile(filepath.Join(launch.Root, file), []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := openScreen(t, launch)
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("read the files")
	s.frames(2)
	s.click("send")
	const done = "2 reads · done"
	waitForFrame(t, s, func() bool { return strings.Contains(s.accessible(), done) })
	// Sample the background above the glyphs, away from the status gutter.
	green := func(fraction float64) uint8 {
		row := visibleToolRow(t, s, "conversation", done)
		return s.r.Image().RGBAAt(int(row.X+fraction*row.W), int(row.Y+2)).G
	}
	s.frames(4)
	s.capture("desktop-tool-wave")
	left, right := green(.1), green(.95)
	if left <= right {
		t.Fatalf("expected a left-to-right wave, green: %d -> %d", left, right)
	}
	s.frames(12)
	s.capture("desktop-tool-wash")
	wash := green(.95)
	s.frames(12)
	s.capture("desktop-tool-fade")
	fade := green(.95)
	s.wait()
	s.capture("desktop-tool-settled")
	if base := green(.95); !(wash > fade && fade > base && base == right) {
		t.Fatalf("wave did not fade to the original surface: %d -> %d -> %d, original %d", wash, fade, base, right)
	}
}

func TestToolActivityAtLargerTextScale(t *testing.T) {
	const selection = "Alpha e\u0301 output"
	launch := sessionLaunch(t, &batchFixture{})
	for file, data := range map[string]string{"Alpha.txt": selection + "\n", "Beta.txt": "second result\n"} {
		if err := os.WriteFile(filepath.Join(launch.Root, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("start-prompt")
	u.TextInput("inspect both files")
	s.frames(2)
	s.click("start-new")
	s.wait()
	batch, ok := u.Bounds("activity-calls")
	if !ok || batch.H <= 0 || !u.Visible("activity-calls") {
		t.Fatal("batch list is not visible")
	}

	const scale = 1.5
	if err := s.r.SetTextScale(scale); err != nil {
		t.Fatal(err)
	}
	if err := u.SetTextScale(scale); err != nil {
		t.Fatal(err)
	}
	s.frames(3)
	scaled, _ := u.Bounds("activity-calls")
	if scaled.H != batch.H*scale {
		t.Fatalf("batch shows a different number of rows at larger text scale: height %g → %g", batch.H, scaled.H)
	}

	// At this scale, the Inspect label extends beyond its unscaled hit area.
	group := visibleToolRow(t, s, "conversation", "▸ 2 reads · done")
	x, y := group.X+group.W-80, group.Y+group.H/2
	u.PointerMove(x, y)
	s.capture("desktop-tool-activity-scaled")
	u.PointerDown(x, y)
	u.PointerUp(x, y)
	s.frames(3)
	if !u.Visible("activity-follow") {
		t.Fatal("click on scaled Inspect action did not hold the batch")
	}
	clickNamedRow(t, s, "Alpha.txt")

	detail := visibleToolNode(t, s, "inspect-body", selection)
	prefix, _, _ := strings.Cut(detail.Name, selection)
	measure := func(text string) float64 {
		width, _ := s.r.MeasureWidget(&f.Widget{Kind: f.TextKind, Text: text, FontFamily: f.MonospaceFont, Size: 13, Weight: 400})
		return width
	}
	clip := new(testClipboard)
	u.Clipboard = clip
	b := detail.VisibleBounds
	x, y = b.X+7+measure(prefix), b.Y+b.H/2
	u.PointerDown(x, y)
	x = b.X + 7 + measure(prefix+selection)
	u.PointerMove(x, y)
	u.PointerUp(x, y)
	s.frames(2)
	s.click("copy-selection")
	if clip.text != selection {
		t.Fatalf("copy at larger text scale: got %q, want %q", clip.text, selection)
	}
}

func visibleToolRow(t *testing.T, s *screen, widget, name string) f.Rect {
	t.Helper()
	return visibleToolNode(t, s, widget, name).VisibleBounds
}

func visibleToolNode(t *testing.T, s *screen, widget, name string) f.AccessibilityNode {
	t.Helper()
	for _, node := range s.v.UI.AccessibilityTree() {
		if strings.HasPrefix(node.WidgetID, widget+"::a11y:row:") && strings.Contains(node.Name, name) && node.VisibleBounds.W > 0 && node.VisibleBounds.H > 0 {
			return node
		}
	}
	t.Fatalf("no visible %s row containing %q", widget, name)
	return f.AccessibilityNode{}
}
