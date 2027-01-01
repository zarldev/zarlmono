package platform_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/capability"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/config"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
)

func TestCapabilityCatalogRejectsDuplicateIDsAndCopiesMetadata(t *testing.T) {
	catalog, err := capability.NewCatalog(capability.Descriptor{
		ID: capability.ID("tool.bash"), Kind: capability.KindTool, Title: "Bash",
		Metadata: map[string]string{"source": "harness"},
	})
	if err != nil {
		t.Fatal(err)
	}
	item, _ := catalog.Get(capability.ID("tool.bash"))
	item.Metadata["source"] = "mutated"
	stored, _ := catalog.Get(capability.ID("tool.bash"))
	if stored.Metadata["source"] != "harness" {
		t.Fatalf("catalog metadata was mutated through a descriptor copy")
	}
	if err := catalog.Register(capability.Descriptor{ID: capability.ID("tool.bash"), Kind: capability.KindTool, Title: "Duplicate"}); err == nil {
		t.Fatal("duplicate capability registration unexpectedly succeeded")
	}
}

func TestProfileMergeUsesNarrowestOverrides(t *testing.T) {
	merged := config.Merge(
		config.Profile{Scope: config.ScopeGlobal, Theme: "dark", Enabled: map[string]bool{"tool.bash": true}},
		config.Profile{Scope: config.ScopeWorkspace, Theme: "high-contrast", Enabled: map[string]bool{"tool.bash": false}},
	)
	if merged.Theme != "high-contrast" || merged.Enabled["tool.bash"] {
		t.Fatalf("unexpected merged profile: %#v", merged)
	}
}

func TestRuntimeProjectionCopiesSnapshotsAndTracksAgent(t *testing.T) {
	projector := runtime.NewProjector()
	now := time.Now()
	projector.Apply(runtime.Event{Sequence: 1, At: now, Kind: runtime.EventAgentStarted, TaskID: "task-1", AgentID: "root", Status: "running", Summary: "started"})
	projector.Apply(runtime.Event{Sequence: 2, At: now.Add(time.Second), Kind: runtime.EventToolStarted, TaskID: "task-1", AgentID: "child", ParentAgentID: "root", Status: "running", Summary: "working"})
	projector.Apply(runtime.Event{Sequence: 3, At: now.Add(3 * time.Second), Kind: runtime.EventAgentFinished, TaskID: "task-1", AgentID: "child", Status: "done", Duration: 1500 * time.Millisecond, Summary: "finished"})
	snapshot := projector.Snapshot()
	if got, ok := snapshot.Agent("child"); !ok || got.ParentID != "root" {
		t.Fatalf("child agent projection = %#v, %t", got, ok)
	}
	if got, _ := snapshot.Agent("child"); got.Elapsed(now.Add(10*time.Second)) != 1500*time.Millisecond {
		t.Fatalf("finished agent elapsed = %s, want 1.5s", got.Elapsed(now.Add(10*time.Second)))
	}
	snapshot.Agents["child"] = runtime.Agent{}
	if got, _ := projector.Snapshot().Agent("child"); got.ParentID != "root" {
		t.Fatal("runtime snapshot exposed mutable agent state")
	}
}

func TestRuntimeParentAttribution(t *testing.T) {
	p := runtime.NewProjector()
	now := time.Now()
	for _, e := range []runtime.Event{
		{Kind: runtime.EventAgentStarted, AgentID: "root", TaskID: "root", Status: "running"},
		{Kind: runtime.EventToolStarted, TaskID: "root", InvocationID: "spawn-A"},
		{Kind: runtime.EventToolStarted, TaskID: "other", InvocationID: "spawn-B"},
		{Kind: runtime.EventAgentStarted, AgentID: "child", TaskID: "child", ParentInvocationID: "spawn-A", Status: "running", Summary: "check source"},
		{Kind: runtime.EventToolFinished, AgentID: "child", TaskID: "child", Status: "failed"},
	} {
		e.At = now
		p.Apply(e)
	}
	snapshot := p.Snapshot()
	child, ok := snapshot.Agent("child")
	if !ok || child.ParentID != "root" || child.Status != "running" || child.Purpose != "check source" || snapshot.Sequence != 5 {
		t.Fatalf("unexpected child: %+v, sequence %d", child, snapshot.Sequence)
	}
	p.Apply(runtime.Event{Kind: runtime.EventAgentFinished, At: now.Add(time.Second), AgentID: "child", Status: "completed"})
	if got, _ := p.Snapshot().Agent("child"); got.Elapsed(now.Add(time.Minute)) != time.Second || got.ParentID != "root" {
		t.Fatalf("incorrect settled child: %+v", got)
	}
}
