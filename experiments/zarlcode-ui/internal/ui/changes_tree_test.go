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
		transcript.DiffAdded{TurnID: "turn", Path: "src/ui/view.go", Diff: "+first ui"},
		transcript.DiffAdded{TurnID: "turn", Path: "tests/view.go", Diff: "+tests only"},
		transcript.DiffAdded{TurnID: "turn", Path: "src/ui/view.go", Diff: "+second ui"},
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
	s.click("revision-older")
	if got := s.accessible(); !strings.Contains(got, "+first ui") || strings.Contains(got, "+second ui") || s.text("revision-label") != "Rev 1/2" {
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
