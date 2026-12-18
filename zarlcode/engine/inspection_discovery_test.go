package engine_test

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/ai/tools/search"
)

func TestInspectionRetainsDiscoveryErrorsUntilTurnRefresh(t *testing.T) {
	root := t.TempDir()
	instructionPath := filepath.Join(root, "AGENTS.md")
	agentPath := filepath.Join(root, ".zarlcode", "agents", "cached.md")
	mustWrite(t, instructionPath, "\x00")
	mustWrite(t, agentPath, "not frontmatter")
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	live := engine.NewLiveRunner(&requestRecordingProvider{}, ws, "local")
	defer live.Close(t.Context())
	first := live.Inspect(t.Context())
	assertDiscoveryDiagnostics(t, first)

	mustWrite(t, instructionPath, "Repaired instructions.")
	mustWrite(t, agentPath, "---\nname: cached\ndescription: repaired agent\n---\nReview code.\n")
	cached := live.Inspect(t.Context())
	assertDiscoveryDiagnostics(t, cached)
	for _, agent := range cached.Agents {
		if agent.Name == "cached" {
			t.Fatal("inspection reread the repaired agent")
		}
	}
	if err := live.RunTurn(t.Context(), "Reply done."); err != nil {
		t.Fatal(err)
	}
	refreshed := live.Inspect(t.Context())
	for _, diagnostic := range refreshed.Errors {
		if strings.HasPrefix(diagnostic, "instructions:") || strings.HasPrefix(diagnostic, "catalog:") {
			t.Fatalf("stale discovery diagnostic after turn: %s", diagnostic)
		}
	}
	assertInstructionSnapshotContains(t, refreshed.PromptSystem, "Repaired instructions.")
	for _, agent := range refreshed.Agents {
		if agent.Name == "cached" && agent.Description == "repaired agent" {
			return
		}
	}
	t.Fatal("turn did not publish the repaired agent")
}

func assertDiscoveryDiagnostics(t *testing.T, inspection engine.Inspection) {
	t.Helper()
	var instruction, agent bool
	for _, diagnostic := range inspection.Errors {
		instruction = instruction || (strings.HasPrefix(diagnostic, "instructions:") && strings.Contains(diagnostic, "AGENTS.md"))
		agent = agent || (strings.HasPrefix(diagnostic, "catalog:") && strings.Contains(diagnostic, "cached.md"))
	}
	if !instruction || !agent {
		t.Fatalf("missing published discovery diagnostics: %v", inspection.Errors)
	}
}

type gatedSearch struct {
	tools.Tool
	pause func()
}

func (s gatedSearch) Definition() tools.ToolSpec {
	s.pause()
	return s.Tool.Definition()
}

// Pause inspection after snapshot capture but before prompt construction.
// The turn must be able to publish beta without changing the in-flight alpha.
func TestInspectionDuringTurnRefresh(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	writeGeneration := func(marker string) {
		mustWrite(t, filepath.Join(root, "AGENTS.md"), "generation-"+marker)
		mustWrite(t, filepath.Join(root, ".zarlcode", "agents", "reviewer.md"), "---\nname: reviewer\ndescription: "+marker+"\n---\nReview.\n")
	}
	writeGeneration("alpha")
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	live := engine.NewLiveRunner(&requestRecordingProvider{}, ws, "local")
	defer live.Close(t.Context())
	entered, release := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	live.SetWebSearch(gatedSearch{search.NewSearxng("http://127.0.0.1:8080"), func() {
		if first.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	}})
	writeGeneration("beta")
	done := make(chan engine.Inspection, 1)
	ctx := t.Context()
	go func() { done <- live.Inspect(ctx) }()
	select {
	case <-entered:
	case got := <-done:
		t.Fatalf("inspection returned before search registration: %v", got.Errors)
	}
	err = live.RunTurn(t.Context(), "Reply done.")
	close(release)
	old := <-done
	if err != nil {
		t.Fatal(err)
	}
	check := func(view engine.Inspection, want string) {
		t.Helper()
		if len(view.Agents) != 1 || view.Agents[0].Description != want {
			t.Fatalf("want %s agent; got %v (errors %v)", want, view.Agents, view.Errors)
		}
		assertInstructionSnapshotContains(t, view.PromptSystem, "generation-"+want)
	}
	check(old, "alpha")
	check(live.Inspect(t.Context()), "beta")
}
