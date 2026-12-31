package session_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestResumeDiffOwnership(t *testing.T) {
	const task, path, body = "turn", "target.txt", "-before\n+after"
	edit := transcript.ToolStarted{TurnID: task, ExecutionID: "edit-1", ToolID: "same-provider-id", Name: "edit", Input: `{"path":"target.txt"}`, Argument: path}
	second := edit
	second.ExecutionID = "edit-2"
	read := transcript.ToolStarted{TurnID: task, ExecutionID: "read", ToolID: "read", Name: "read", Input: edit.Input}
	finished := transcript.ToolFinished{ExecutionID: edit.ExecutionID, ToolID: edit.ToolID}
	finishedSecond := transcript.ToolFinished{ExecutionID: second.ExecutionID, ToolID: second.ToolID}
	finishedRead := transcript.ToolFinished{ExecutionID: read.ExecutionID, ToolID: read.ToolID}
	failed := finished
	failed.Failed = true
	failed.FailureKind = "execution"
	diff := transcript.DiffAdded{TurnID: task, Path: path, Diff: body}
	withInput := func(input string) transcript.ToolStarted {
		call := edit
		call.Input = input
		return call
	}
	for _, tc := range []struct {
		name   string
		events []any
		owner  int
	}{
		{name: "adjacent successful edit", events: []any{edit, diff, finished}, owner: 1},
		{name: "different task", events: []any{edit, transcript.DiffAdded{TurnID: "another-turn", Path: path, Diff: body}, finished}},
		{name: "different path despite matching hint", events: []any{withInput(`{"path":"other.txt"}`), diff, finished}},
		{name: "path alias is not exact", events: []any{withInput(`{"path":"./target.txt"}`), diff, finished}},
		{name: "hint without structured path", events: []any{withInput(`{"note":"target.txt"}`), diff, finished}},
		{name: "duplicate path", events: []any{withInput(`{"path":"other.txt","path":"target.txt"}`), diff, finished}},
		{name: "failed edit", events: []any{edit, diff, failed}},
		{name: "completed before diff", events: []any{edit, finished, diff}},
		{name: "intervening read", events: []any{edit, read, finishedRead, diff, finished}},
		{name: "overlapping same path", events: []any{edit, second, diff, finished, finishedSecond}},
		{name: "overlapping failed edit could have emitted the diff", events: []any{edit, second, diff, failed, finishedSecond}},
		{name: "finished same-path occurrence is not ambiguous", events: []any{edit, finished, second, diff, finishedSecond}, owner: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reducer := transcript.NewReducer()
			for _, event := range tc.events {
				if _, err := reducer.Apply(event); err != nil {
					t.Fatalf("apply %T: %v", event, err)
				}
			}
			thread := resumeDiffFixture(t, reducer.Thread())
			checkRestoredDiffOwner(t, thread, path, body, tc.owner)
		})
	}
}

func TestResumeDiffPrefersRecordedToolParent(t *testing.T) {
	const task, path, body = "turn", "target.txt", "-before\n+after"
	for _, tc := range []struct {
		name  string
		tool  string
		owner int
	}{
		{name: "explicit edit resolves overlap", tool: "edit", owner: 1},
		{name: "wrong explicit parent does not fall back", tool: "read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reducer := transcript.NewReducer()
			for _, call := range []transcript.ToolStarted{
				{TurnID: task, ExecutionID: "explicit-parent", ToolID: "first", Name: tc.tool, Input: `{"path":"target.txt"}`},
				{TurnID: task, ExecutionID: "adjacent-edit", ToolID: "second", Name: "edit", Input: `{"path":"target.txt"}`},
			} {
				if _, err := reducer.Apply(call); err != nil {
					t.Fatal(err)
				}
			}
			builder := transcript.NewBuilderFrom(reducer.Thread())
			builder.AddDiff(task, builder.ToolExecutionEntryID("explicit-parent", "first"), path, body)
			builder.FinishToolExecution("explicit-parent", "first", "", "", 0, false)
			builder.FinishToolExecution("adjacent-edit", "second", "", "", 0, false)
			thread := resumeDiffFixture(t, builder.Thread())
			checkRestoredDiffOwner(t, thread, path, body, tc.owner)
		})
	}
}

func resumeDiffFixture(t *testing.T, saved transcript.Thread) session.Thread {
	t.Helper()
	launch := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		t.Error("resuming a recorded diff requested a model completion")
		return func(func(llm.CompletionChunk, error) bool) {}
	})
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "diffs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	launch.Store = store
	record := db.SessionRecord{ID: "diff-history", Workspace: launch.Root, Label: "Recorded diff", Model: "fixture", CreatedAt: time.Now()}
	update, err := engine.TranscriptUpdate(record, 0, saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CommitCompletedTurn(t.Context(), record, update); err != nil {
		t.Fatal(err)
	}
	thread, _, err := session.Resume(t.Context(), launch, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(thread.Close)
	return thread
}

func checkRestoredDiffOwner(t *testing.T, thread session.Thread, path, body string, owner int) {
	t.Helper()
	var diffRows []int
	for row := range thread.Len() {
		speaker, text := thread.Message(row)
		if speaker == "diff" && text == path {
			diffRows = append(diffRows, row)
		}
	}
	if len(diffRows) != 1 {
		t.Fatalf("diff rows for %q = %v, want exactly one", path, diffRows)
	}
	diffRow := diffRows[0]
	change := session.Change{Path: path, Diff: body, File: "No file snapshot in saved transcript."}
	if got := thread.ChangeAt(diffRow); got != change {
		t.Errorf("diff row %d = %+v, want %+v", diffRow, got, change)
	}
	if n := thread.FileCount(); n != 1 {
		t.Fatalf("file count = %d, want 1", n)
	}
	if got := thread.File(0); got != change {
		t.Errorf("latest file change = %+v, want %+v", got, change)
	}
	if owner > thread.CallCount() {
		t.Fatalf("owning call %d missing from %d calls", owner, thread.CallCount())
	}
	for id := 1; id <= thread.CallCount(); id++ {
		want := 0
		if id == owner {
			want = diffRow
		}
		if got := thread.Tool(id).ChangeMessage; got != want {
			t.Errorf("tool call %d (%s) links diff row %d, want %d", id, thread.Tool(id).Name, got, want)
		}
	}
}
