package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

const delegationBadge = "sub-agent-status"

type delegationProvider struct {
	finishChild, finishRoot chan struct{}
	childReply              llm.CompletionChunk
	rootCalls               int
}

func (*delegationProvider) Name() string { return "delegation-fixture" }

func (p *delegationProvider) Complete(ctx context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		if taskscope.DepthFrom(ctx) > 0 {
			select {
			case <-p.finishChild:
				yield(p.childReply, nil)
			case <-ctx.Done():
			}
			return
		}
		p.rootCalls++
		if p.rootCalls == 1 {
			yield(delegationTool("plan", "update_plan", `{"plan":[{"step":"inspect","status":"in_progress"}]}`), nil)
			return
		}
		if p.rootCalls == 2 {
			yield(delegationTool("spawn", "agent_spawn", `{"prompt":"Inspect the fixture independently","mode":"explore","max_iterations":1}`), nil)
			return
		}
		select {
		case <-p.finishRoot:
			yield(llm.CompletionChunk{Content: "Parent finished."}, nil)
		case <-ctx.Done():
		}
	}
}

func delegationTool(id, name, args string) llm.CompletionChunk {
	return llm.CompletionChunk{ToolCalls: []llm.ToolCall{{
		ID: id, Type: "function", Function: llm.ToolCallFunction{Name: name, Arguments: args},
	}}}
}

func TestComposerDelegation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		childReply llm.CompletionChunk
		settled    string
	}{
		{name: "completed", childReply: llm.CompletionChunk{Content: "Child finished."}, settled: "1 sub-agent done"},
		{name: "iteration limit", childReply: delegationTool("list", "ls", `{"path":"."}`), settled: "1 sub-agent · 1 failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &delegationProvider{finishChild: make(chan struct{}), finishRoot: make(chan struct{}), childReply: tc.childReply}
			launch := sessionLaunch(t, provider)
			settings := engine.NewSettings(launch.Store, nil, nil, launch.Root)
			for key, value := range map[string]string{
				prefs.KeySpawnEnabled:                  "on",
				prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
			} {
				if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, value); err != nil {
					t.Fatal(err)
				}
			}
			s := openScreen(t, launch)
			s.click("skip")
			if s.v.UI.Visible(delegationBadge) {
				t.Fatal("unexpected badge before delegation")
			}
			send := func(prompt string) {
				s.click("draft")
				s.v.UI.TextInput(prompt)
				s.frames(2)
				s.click("send")
			}
			send("Delegate a small fixture task")
			waitForFrame(t, s, func() bool { return strings.HasPrefix(s.text(delegationBadge), "1 sub-agent active · ") })
			if got := s.accessible(); strings.Contains(got, "agent_spawn") || !s.v.UI.Visible(delegationBadge) {
				t.Fatal("expected visible delegation without raw tool name:", got)
			}
			if tc.name == "completed" {
				checkComposerPositions(t, s)
				s.capture("desktop-inline-progress")
				initial := s.text(delegationBadge)
				waitForFrame(t, s, func() bool { return s.text(delegationBadge) != initial })
				if got := s.text(delegationBadge); !strings.HasPrefix(got, "1 sub-agent active · ") {
					t.Fatal("elapsed update lost active agent:", got)
				}
			}
			s.click(delegationBadge)
			if got := s.accessible(); !strings.Contains(s.text("inspect-heading"), "Agent runs") || !strings.Contains(got, "Parent:") || !strings.Contains(got, "Inspect the fixture independently") {
				t.Fatal("badge did not open Agents focused on the child:", got)
			}
			close(provider.finishChild)
			waitForFrame(t, s, func() bool { return s.text(delegationBadge) == tc.settled })
			if !s.v.UI.Visible("agent-spinner") {
				t.Fatal("child status settled only after the parent turn")
			}
			close(provider.finishRoot)
			s.wait()
			if got := s.text(delegationBadge); got != tc.settled || !s.v.UI.Visible(delegationBadge) {
				t.Fatalf("settled badge = %q, want %q", got, tc.settled)
			}
			send("Continue without delegation")
			s.wait()
			if s.v.UI.Visible(delegationBadge) {
				t.Fatal("badge counted children from a previous turn:", s.text(delegationBadge))
			}
		})
	}
}

func checkComposerPositions(t *testing.T, s *screen) {
	t.Helper()
	u := s.v.UI
	for _, width := range []int{1000, 640, 1280} {
		if err := s.v.Layout(width, 830); err != nil {
			t.Fatal(err)
		}
		u.Flush()
		u.Update(s.elapsed)
		if err := u.Layout(f.Rect{W: float64(width), H: 830}); err != nil {
			t.Fatal(err)
		}
		bar, _ := u.Bounds("agent-status")
		draft, _ := u.Bounds("draft")
		if gap := draft.Y - bar.Y - bar.H; gap < 0 || gap > 12 {
			t.Fatalf("%d: activity is not immediately above the input: %v vs %v", width, bar, draft)
		}
		end := bar.X
		for _, id := range []string{"agent-spinner", "state", "working-time", delegationBadge, "step-count", "working-details"} {
			b, ok := u.Bounds(id)
			if !ok || !u.Visible(id) || b.W < 12 || b.X < end-1 || b.Y+b.H/2 < bar.Y || b.Y+b.H/2 > bar.Y+bar.H {
				t.Fatalf("%d: %s=%v is not inline within %v after x=%v", width, id, b, bar, end)
			}
			if id != delegationBadge && b.X-end > 8 {
				t.Fatalf("%d: unexpected gap before %s: %v", width, id, b.X-end)
			}
			end = b.X + b.W
		}
		if end < bar.X+bar.W-2 || end > bar.X+bar.W+1 {
			t.Fatalf("%d: heartbeat ends at %v, want %v", width, end, bar.X+bar.W)
		}
	}
}

func TestDelegationProjectionTracksPendingReceipts(t *testing.T) {
	p := platformruntime.NewProjector()
	at := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		name     string
		event    platformruntime.Event
		starting int
		active   int
		failed   int
		focus    string
	}{
		{name: "root", event: platformruntime.Event{Kind: platformruntime.EventAgentStarted, AgentID: "root", Root: true}},
		{name: "spawn", event: platformruntime.Event{Kind: platformruntime.EventToolStarted, TaskID: "root", InvocationID: "first", Spawn: true}, starting: 1},
		{name: "receipt before child", event: platformruntime.Event{Kind: platformruntime.EventToolFinished, TaskID: "root", InvocationID: "first", Status: "completed"}, starting: 1},
		{name: "replace reservation", event: platformruntime.Event{Kind: platformruntime.EventAgentStarted, AgentID: "child-a", ParentInvocationID: "first"}, active: 1, focus: "child-a"},
		{name: "another spawn", event: platformruntime.Event{Kind: platformruntime.EventToolStarted, TaskID: "root", InvocationID: "second", Spawn: true}, starting: 1, active: 1, focus: "child-a"},
		{name: "parallel child", event: platformruntime.Event{Kind: platformruntime.EventAgentStarted, AgentID: "child-b", ParentInvocationID: "second"}, active: 2, focus: "child-b"},
		{name: "third spawn", event: platformruntime.Event{Kind: platformruntime.EventToolStarted, TaskID: "root", InvocationID: "third", Spawn: true}, starting: 1, active: 2, focus: "child-b"},
		{name: "launch failed", event: platformruntime.Event{Kind: platformruntime.EventToolFinished, TaskID: "root", InvocationID: "third", Status: "failed"}, active: 2, failed: 1, focus: "child-b"},
		{name: "new root", event: platformruntime.Event{Kind: platformruntime.EventAgentStarted, AgentID: "next", Root: true}},
		{name: "late update from previous turn", event: platformruntime.Event{Kind: platformruntime.EventAgentFinished, AgentID: "child-a", Status: "error"}},
	} {
		step.event.At = at
		p.Apply(step.event)
		got := p.Delegation(time.Time{})
		if got.Starting != step.starting || got.Active != step.active || got.Failed != step.failed || got.Focus.ID != step.focus {
			t.Fatalf("%s: got starting=%d active=%d failed=%d focus=%q; want %d,%d,%d,%q", step.name, got.Starting, got.Active, got.Failed, got.Focus.ID, step.starting, step.active, step.failed, step.focus)
		}
		at = at.Add(time.Second)
		if got := p.Delegation(at); got != (platformruntime.Delegation{}) {
			t.Fatalf("%s: previous root visible while next turn starts: %+v", step.name, got)
		}
	}
}
