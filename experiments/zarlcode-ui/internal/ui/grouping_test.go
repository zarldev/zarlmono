package ui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

func TestGroupActivity(t *testing.T) {
	tool := func(id int, name, key, parent string, done bool, failure string) ui.ActivityEntry {
		return ui.ActivityEntry{Who: "tool", ID: id, Call: session.Call{Name: name, Key: key, Parent: parent, Done: done, Failure: failure}}
	}
	entries := []ui.ActivityEntry{
		tool(1, "program", "batch", "", true, ""),
		tool(2, "read", "read", "batch", true, ""),
		tool(3, "edit", "edit", "batch", true, "bad patch"),
		{Who: "diff", Text: "src/file.go"},
		{Who: "zarlcode", Text: "next"},
		tool(4, "bash", "shell1", "", true, ""),
		tool(5, "bash", "shell2", "", false, ""),
		{Who: "diff", Text: "src/other.go"},
		{Who: "you", Text: "another turn"},
		tool(6, "bash", "shell3", "", true, ""),
		tool(7, "read", "single", "", true, ""),
	}
	rows := ui.GroupActivity(entries)
	if !rows[0].Header || rows[0].Group != 1 || rows[0].Count != 2 || rows[0].Status != ui.ActivityStates.FAILED {
		t.Fatalf("program header: %+v", rows[0])
	}
	for _, i := range []int{1, 2, 3} {
		if rows[i].Group != 1 || rows[i].Header {
			t.Fatalf("program member %d: %+v", i, rows[i])
		}
	}
	if rows[5].Group != 4 || !rows[5].Header || rows[5].Count != 2 || rows[5].Status != ui.ActivityStates.RUNNING || rows[6].Group != 4 || rows[7].Group != 4 {
		t.Fatalf("shell group: %+v", rows[5:8])
	}
	for _, i := range []int{4, 8, 9, 10} {
		if rows[i].Group != 0 || rows[i].Header {
			t.Fatalf("ungrouped row %d: %+v", i, rows[i])
		}
	}
}

func TestGroupActivityCountsOnlyOperations(t *testing.T) {
	for _, tc := range []struct {
		name, root        string
		failures, skipped int
	}{
		{name: "deadline during first command", root: "program", failures: 1, skipped: 5},
		{name: "budget rejected before dispatch", root: "program", skipped: 6},
		{name: "script failed after successful commands", root: "program"},
		{name: "first standalone command failed", root: "bash", failures: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []ui.ActivityEntry{{Who: "tool", ID: 1, Call: session.Call{Name: tc.root, Key: "first", Done: true, Failure: "budget"}}}
			parent := ""
			if tc.root == "program" {
				parent = "first"
			}
			for i := range 6 {
				if parent == "" && i == 0 {
					continue // The first standalone bash is itself an operation.
				}
				call := session.Call{Name: "bash", Parent: parent, Done: true}
				switch {
				case i < tc.failures:
					call.Failure = "budget"
				case i < tc.failures+tc.skipped:
					call.SkipReason = "budget"
				}
				entries = append(entries, ui.ActivityEntry{Who: "tool", ID: len(entries) + 1, Call: call})
			}
			row := ui.GroupActivity(entries)[0]
			if !row.Header || row.Count != 6 || row.Status != ui.ActivityStates.FAILED || row.Failures != tc.failures || row.Skipped != tc.skipped {
				t.Fatalf("header = %+v, want 6 operations, %d failed, %d skipped", row, tc.failures, tc.skipped)
			}
		})
	}
}

func TestGroupActivityRestoredParentAndReusedKey(t *testing.T) {
	entries := []ui.ActivityEntry{
		{Who: "tool", ID: 1, Call: session.Call{Name: "program", Key: "reused", Done: true}},
		{Who: "tool", ID: 2, Call: session.Call{Name: "read", Key: "first", Parent: "reused", Done: true}},
		{Who: "you", Text: "next turn"},
		{Who: "tool", ID: 3, Call: session.Call{Name: "program", Key: "reused", Done: true}},
		{Who: "tool", ID: 4, Call: session.Call{Name: "read", Key: "second", Parent: "reused", Done: true}},
	}
	rows := ui.GroupActivity(entries)
	if rows[0].Count != 1 || rows[1].Group != 1 || rows[3].Count != 1 || rows[4].Group != 3 {
		t.Fatalf("restored occurrences: %+v", rows)
	}
}

func TestGroupActivityLateChild(t *testing.T) {
	entries := []ui.ActivityEntry{{Who: "tool", ID: 1, Call: session.Call{Name: "program", Key: "batch"}}}
	if row := ui.GroupActivity(entries)[0]; row.Group != 0 || row.Header {
		t.Fatalf("premature disclosure: %+v", row)
	}
	entries = append(entries, ui.ActivityEntry{Who: "tool", ID: 2, Call: session.Call{Name: "read", Key: "child", Parent: "batch"}})
	rows := ui.GroupActivity(entries)
	if !rows[0].Header || rows[0].Count != 1 || rows[0].Status != ui.ActivityStates.RUNNING || rows[1].Group != 1 {
		t.Fatalf("live child: %+v", rows)
	}
	entries[0].Call.Done, entries[1].Call.Done = true, true
	if row := ui.GroupActivity(entries)[0]; row.Status != ui.ActivityStates.DONE {
		t.Fatalf("settled header: %+v", row)
	}
}
