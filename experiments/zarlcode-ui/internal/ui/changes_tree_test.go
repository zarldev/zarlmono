package ui_test

import (
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestChangesTree(t *testing.T) {
	launch := sessionLaunch(t, runFixture{})
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.TurnStarted{TurnID: "turn"},
		transcript.DiffAdded{TurnID: "turn", Path: "tests/view.go", Diff: "+tests only"},
		transcript.DiffAdded{TurnID: "turn", Path: "src/ui/view.go", Diff: "+first ui"},
		transcript.DiffAdded{TurnID: "turn", Path: "src/ui/view.go", Diff: "--- a/src/ui/view.go\n+++ b/src/ui/view.go\n@@ -38,3 +38,4 @@ func render() {\n context\n-old ui\n+second ui\n+new action\n }\n@@ -90 +91 @@\n-old label\n+new label"},
		transcript.TurnFinished{TurnID: "turn"},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	record := db.SessionRecord{ID: "tree-fixture", Workspace: launch.Root, Label: "Saved changes", Model: "fixture", CreatedAt: time.Now()}
	update, err := engine.TranscriptUpdate(record, 0, reducer.Thread())
	if err != nil {
		t.Fatal(err)
	}
	if err := launch.Store.CommitCompletedTurn(t.Context(), record, update); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	s.click("recent")
	s.wait()
	s.click("inspect-changes")
	if got := s.accessible(); !strings.Contains(got, "+second ui") || !strings.Contains(got, "Collapse folder src/ui/") || s.text("revision-label") != "Rev 2/2" {
		t.Fatal("missing latest revision", got)
	}
	if s.text("inspect-heading") != "1/2  src/ui/view.go" || !strings.Contains(s.accessible(), "src/ui/view.go · +3 -2") {
		t.Fatal("expected tree-order position and hunk-only line counts", s.accessible())
	}
	s.capture("inspector-changes")
	pressCommandKey(t, s, f.KeyEqual, f.Modifiers{Control: true})
	s.capture("inspector-changes-zoom")
	if err := s.v.Layout(640, 540); err != nil {
		t.Fatal(err)
	}
	u := s.v.UI
	compactFrame := func() {
		t.Helper()
		s.v.Update()
		u.Flush()
		s.elapsed += time.Second / 30
		u.Update(s.elapsed)
		if err := u.Layout(f.Rect{W: 640, H: 540}); err != nil {
			t.Fatal(err)
		}
		u.DrawViewport(s.r, f.Rect{W: 640, H: 540})
	}
	compactFrame()
	// At compact widths the inspector replaces chat on demand.
	button, _ := u.Bounds("inspector-toggle")
	u.PointerDown(button.X+8, button.Y+8)
	u.PointerUp(button.X+8, button.Y+8)
	compactFrame()
	compactFrame()
	for _, id := range []string{"inspect-diff", "inspect-file", "revision-older", "revision-newer", "changes-next", "inspect-body"} {
		if b, ok := u.Bounds(id); !ok || !u.Visible(id) || b.W < 20 || b.X < 0 || b.X+b.W > 641 || b.Y+b.H > 541 {
			t.Errorf("unreachable compact control %s: %v", id, b)
		}
	}
	s.capture("inspector-changes-compact")
	before, _ := u.Bounds("inspect-body")
	fold, _ := u.Bounds("changes-tree-toggle")
	u.PointerDown(fold.X+8, fold.Y+8)
	u.PointerUp(fold.X+8, fold.Y+8)
	compactFrame()
	compactFrame()
	if after, _ := u.Bounds("inspect-body"); u.Visible("changed-files") || after.H <= before.H || s.text("revision-label") != "Rev 2/2" {
		t.Fatal("reading mode did not reclaim the tree space or lost the selected revision", before, after)
	}
	s.capture("inspector-diff-compact")
	s.frames(3)
	pressCommandKey(t, s, f.Key0, f.Modifiers{Control: true})
	// Drag from the gutter across two lines: painted numbers are not patch text.
	clip := new(testClipboard)
	u.Clipboard = clip
	body, _ := u.Bounds("inspect-body")
	start := body.Y + 4*22 + 10
	u.PointerDown(body.X+10, start)
	u.PointerMove(body.X+210, start+22)
	u.PointerUp(body.X+210, start+22)
	s.frames(2)
	s.click("copy-selection")
	if clip.text != "-old ui\n+second ui" {
		t.Fatalf("diff selection included decoration or lost source text: %q", clip.text)
	}
	s.click("changes-tree-toggle")
	s.click("revision-older")
	if got := s.accessible(); !strings.Contains(got, "+first ui") || strings.Contains(got, "+second ui") || strings.Contains(got, "+3 -2") || s.text("revision-label") != "Rev 1/2" {
		t.Fatal("wrong earlier revision", got)
	}
	s.click("inspect-file")
	if got := s.accessible(); !strings.Contains(got, "No file snapshot") {
		t.Fatal("file contents reconstructed on resume", got)
	}
	s.click("inspect-diff")
	if got := s.accessible(); !strings.Contains(got, "+first ui") {
		t.Fatal("switching reader lost revision", got)
	}
	s.click("revision-newer")
	if got := s.accessible(); !strings.Contains(got, "+second ui") {
		t.Fatal("newer revision missing", got)
	}
	clickNamedRow(t, s, "Collapse folder src/")
	if got := s.accessible(); !strings.Contains(got, "Expand folder src/") || strings.Contains(got, "Collapse folder src/ui/") {
		t.Fatal("folder did not collapse", got)
	}
	pressCommandKey(t, s, f.KeyRight, f.Modifiers{})
	if got := s.accessible(); !strings.Contains(got, "Collapse folder src/ui/") {
		t.Fatal("Right did not expand folder", got)
	}
	pressCommandKey(t, s, f.KeyLeft, f.Modifiers{})
	clickNamedRow(t, s, "tests/view.go")
	if got := s.accessible(); !strings.Contains(got, "+tests only") || strings.Contains(got, "+second ui") || s.v.UI.Visible("revision-label") {
		t.Fatal("file match used basename instead of path", got)
	}
	s.click("new")
	s.click("inspect-changes")
	if got := s.accessible(); strings.Contains(got, "view.go") || !strings.Contains(got, "no recorded file changes") {
		t.Fatal("stale change rows", got)
	}
	clickNamedRow(t, s, "Saved changes")
	if got := s.accessible(); !strings.Contains(got, "+tests only") || !strings.Contains(got, "Expand folder src/") {
		t.Fatal("selection or folder state lost on session switch", got)
	}
	s.click("changes-prev")
	if got := s.accessible(); !strings.Contains(got, "Collapse folder src/ui/") || !strings.Contains(got, "+second ui") || s.text("revision-label") != "Rev 2/2" {
		t.Fatalf("file navigation did not reveal the selected path: %s", got)
	}
	s.click("changes-next")
	if got := s.accessible(); !strings.Contains(got, "+tests only") {
		t.Fatalf("wrong next file: %s", got)
	}
}
