package session_test

import (
	"context"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestResumeRestoresRecordedChildRun(t *testing.T) {
	const (
		root        = "root-turn"
		child       = "child-turn"
		toolID      = "reused-provider-tool-id"
		question    = "Inspect the workspace"
		progress    = "I will delegate the inspection."
		answer      = "The inspection is complete."
		childResult = "Child inspection findings."
	)
	var requested atomic.Bool
	launch := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		requested.Store(true)
		return func(func(llm.CompletionChunk, error) bool) {}
	})
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	launch.Store = store

	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.UserSubmitted{Text: question},
		transcript.TurnStarted{TurnID: root},
		transcript.AssistantDelta{TurnID: root, Delta: progress},
		transcript.AssistantSegmentFinished{TurnID: root},
		transcript.SkillLoaded{TurnID: root, Name: "coordination"},
		transcript.ToolStarted{TurnID: root, ExecutionID: "spawn", ToolID: toolID, Name: "agent_spawn"},
		transcript.SubagentReserved{SpawnExecutionID: "spawn", SpawnToolID: toolID, AgentName: "Reviewer", Prompt: "Inspect the findings"},
		transcript.SubagentStarted{TurnID: child, SpawnExecutionID: "spawn", SpawnToolID: toolID, AgentName: "Reviewer", Provider: "recorded-provider", Model: "recorded-model", Prompt: "Inspect the findings"},
		transcript.ToolFinished{ExecutionID: "spawn", ToolID: toolID},
		transcript.SkillLoaded{TurnID: child, Name: "review"},
		transcript.SkillLoaded{TurnID: child, Name: "read-evidence"},
		transcript.ToolStarted{TurnID: child, ExecutionID: "read", ToolID: toolID, Name: "read", Input: `{"path":"notes.txt"}`},
		transcript.ToolOutputUpdated{ExecutionID: "read", ToolID: toolID, Output: "Recorded note"},
		transcript.ToolFinished{ExecutionID: "read", ToolID: toolID},
		transcript.AssistantDelta{TurnID: child, Delta: childResult},
		transcript.SubagentFinished{TurnID: child, Status: transcript.SubagentCompleted},
		transcript.AssistantDelta{TurnID: root, Delta: answer},
		transcript.TurnFinished{TurnID: root},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatalf("apply %T: %v", event, err)
		}
	}

	record := db.SessionRecord{ID: "child-history", Workspace: launch.Root, Label: "Recorded workspace inspection", Model: "fixture", CreatedAt: time.Now()}
	update, err := engine.TranscriptUpdate(record, 0, reducer.Thread())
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

	// A recorded agent name is not an installed agent definition.
	for _, observed := range thread.ObservedCapabilities() {
		if observed.ID == "agent.Reviewer" || observed.Title == "Reviewer" {
			t.Fatalf("recorded child became a profile: %+v", observed)
		}
	}
	snapshot := thread.RuntimeSnapshot()
	if len(snapshot.Agents) != 2 || len(snapshot.Events) != 0 {
		t.Fatalf("resume should restore two historical runs without live events: %+v", snapshot)
	}
	agent, ok := snapshot.Agent(child)
	if !ok || agent.TaskID != child || agent.ParentID != root || agent.Name != "Reviewer" || agent.Purpose != "Inspect the findings" || agent.Provider != "recorded-provider" || agent.Model != "recorded-model" || agent.Status != "recorded · completed" || agent.RecordOrder == 0 || agent.Result != childResult || agent.Skills != "review, read-evidence" {
		t.Fatalf("restored child evidence: %+v", agent)
	}
	if ids := thread.CallsForTask(root); !slices.Equal(ids, []int{1}) || thread.Tool(1).Name != "agent_spawn" {
		t.Fatalf("root call handles: %v", ids)
	}
	if ids := thread.CallsForTask(child); !slices.Equal(ids, []int{2}) {
		t.Fatalf("child call handles: %v", ids)
	}
	if call := thread.Tool(2); !call.Done || call.TaskID != child || call.Name != "read" || call.Output != "Recorded note" {
		t.Fatalf("restored child call: %+v", call)
	}

	var assistant []string
	var linked []string
	for i := range thread.Len() {
		speaker, text := thread.Message(i)
		if speaker == "zarlcode" {
			assistant = append(assistant, text)
		}
		if run, ok := thread.ResultRun(i); ok {
			linked = append(linked, text)
			if speaker != "zarlcode" || run.TaskID != root || run.Result != answer || run.Skills != "coordination" {
				t.Fatalf("wrong result link for %q: %+v", text, run)
			}
		}
	}
	if !slices.Equal(assistant, []string{progress, answer}) || !slices.Equal(linked, []string{answer}) {
		t.Fatalf("assistant rows = %q; result links = %q", assistant, linked)
	}
	if requested.Load() {
		t.Fatal("resuming history requested a model completion")
	}
}
