package spawn_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func TestResolvedProfileAuthority(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, requested string
		captured, live  spawn.SpawnMode
		want            taskscope.WorkMode
	}{
		{"tighten", "worker", spawn.SpawnModeImplement, spawn.SpawnModeExplore, taskscope.WorkModes.EXPLORE},
		{"relax", "worker", spawn.SpawnModeVerify, spawn.SpawnModeImplement, taskscope.WorkModes.VERIFY},
		{"planner", "unknown", spawn.SpawnModeImplement, spawn.SpawnModeVerify, taskscope.WorkModes.VERIFY},
		{"parent", "worker", spawn.SpawnModeImplement, spawn.SpawnModeImplement, taskscope.WorkModes.EXPLORE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			provider := &scriptedProvider{turns: [][]llm.CompletionChunk{{toolCallChunk("probe", "probe")}, {textChunk("done")}}}
			probe := &modeProbeTool{}
			reg := tools.NewRegistry()
			if err := reg.Register(probe); err != nil {
				t.Fatal(err)
			}
			target := runner.New(runner.ClientFromProvider(provider), runner.WithTools(reg), runner.WithMaxIterations(5))
			planner := &recordingPlanner{plan: spawn.SpawnPlan{Agent: "worker", Mode: spawn.SpawnModeImplement}}
			tool := spawn.New(nil,
				spawn.WithSpawnPlannerCandidates(planner, []spawn.AgentCandidate{{Name: "worker", Mode: tc.captured}}),
				spawn.WithProfileResolver(func(_ context.Context, name string) (spawn.ResolvedProfile, error) {
					if name != "worker" {
						return spawn.ResolvedProfile{}, spawn.ErrUnknownAgent
					}
					return spawn.ResolvedProfile{Runner: target, Mode: tc.live}, nil
				}),
			)
			ctx := t.Context()
			if tc.name == "parent" {
				ctx = taskscope.WithWorkMode(ctx, taskscope.WorkModes.EXPLORE)
			}
			args := tools.ToolParameters{"prompt": "work", "agent": tc.requested, "mode": "implement"}
			result, err := tool.Execute(ctx, tools.ToolCall{ID: "mode", Arguments: args})
			if err != nil || !result.Success || len(probe.seen) != 1 || probe.seen[0] != tc.want {
				t.Fatalf("result=%+v err=%v seen=%v want=%v", result, err, probe.seen, tc.want)
			}
		})
	}
}

func TestResolvedProfileCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	parent := runner.New(runner.ClientFromProvider(&scriptedProvider{}))
	tool := spawn.New(parent, spawn.WithProfileResolver(func(context.Context, string) (spawn.ResolvedProfile, error) {
		cancel()
		return spawn.ResolvedProfile{}, spawn.ErrUnknownAgent
	}))
	call := tools.ToolCall{ID: "cancel", Arguments: tools.ToolParameters{"prompt": "work", "agent": "worker"}}
	result, err := tool.Execute(ctx, call)
	if err != nil || result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.TRANSIENT || !errors.Is(result.Err, context.Canceled) {
		t.Fatalf("expected cancellation, got %+v, %v", result, err)
	}
}

func TestResolvedProfileNoFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		mode spawn.SpawnMode
	}{
		{"lost", spawn.ErrUnknownAgent, ""},
		{"rebuild", errors.New("sensitive-details"), ""},
		{"invalid", nil, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parent := runner.New(runner.ClientFromProvider(&scriptedProvider{}))
			tool := spawn.New(parent,
				spawn.WithSpawnPlannerCandidates(nil, []spawn.AgentCandidate{{Name: "known"}}),
				spawn.WithProfileResolver(func(context.Context, string) (spawn.ResolvedProfile, error) {
					return spawn.ResolvedProfile{Runner: parent, Mode: tc.mode}, tc.err
				}),
			)
			call := tools.ToolCall{ID: "profile", Arguments: tools.ToolParameters{"prompt": "work", "agent": "known"}}
			result, err := tool.Execute(t.Context(), call)
			if err != nil || result.Success || result.Err == nil || result.Err.Kind != tools.Kinds.VALIDATION || strings.Contains(result.Error, "sensitive-details") {
				t.Fatalf("expected terminal profile refusal, got %+v, %v", result, err)
			}
		})
	}
}
