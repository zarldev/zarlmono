package engine_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestReloadDiscovery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	root := t.TempDir()
	ws, err := code.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	provider := &requestRecordingProvider{}
	live := engine.NewLiveRunner(provider, ws, "local")
	ctx := t.Context()
	defer live.Close(ctx)
	initial, err := live.ReloadDiscovery(ctx)
	if err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(root, ".zarlcode", "agents", "worker.md")
	hook := filepath.Join(root, ".zarlcode", "hooks", "never.md")
	marker := filepath.Join(root, "ran-hook")
	doc := filepath.Join(root, "AGENTS.md")
	nested := filepath.Join(root, "sub", "CLAUDE.md")
	skill := filepath.Join(root, ".zarlcode", "skills", "recipe", "SKILL.md")
	mustWrite(t, agent, "not frontmatter")
	mustWrite(t, doc, "root-marker-alpha")
	mustWrite(t, nested, "nested-only-marker")
	mustWrite(t, skill, "---\nname: recipe\ndescription: first\n---\nInstructions.\n")
	mustWrite(t, hook, "---\nname: never\ndescription: fixture\nevent: pre_tool\nmatcher: write\n---\ntouch ran-hook\n")
	report, err := live.ReloadDiscovery(ctx)
	if err != nil || report.Skills != initial.Skills+1 || report.Hooks != initial.Hooks+1 || report.RootInstructions != 1 || report.NestedInstructions != 1 || !strings.Contains(strings.Join(report.Diagnostics, " "), "worker.md") {
		t.Fatalf("partial: %+v, %v (initial %+v)", report, err, initial)
	}
	again, err := live.ReloadDiscovery(ctx)
	if err != nil || !reflect.DeepEqual(report, again) {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	before := live.Inspect(ctx)
	if len(before.Hooks) != report.Hooks || !strings.Contains(before.PromptSystem, "root-marker-alpha") || strings.Contains(before.PromptSystem, "nested-only-marker") {
		t.Fatalf("inspection: %v, hooks %d", before.Errors, len(before.Hooks))
	}
	mustWrite(t, hook, "---\nname: never\ndescription: fixture\nevent: pre_tool\nmatcher: '\\Qwrite'\n---\ntouch ran-hook\n")
	invalid, err := live.ReloadDiscovery(ctx)
	if err != nil || invalid.Hooks != initial.Hooks || !strings.Contains(strings.Join(invalid.Diagnostics, " "), "never.md") || live.Inspect(ctx).PromptSystem == "" {
		t.Fatalf("invalid anchored matcher: %+v %v", invalid, err)
	}
	before = live.Inspect(ctx)
	mustWrite(t, doc, "root-marker-beta")
	mustWrite(t, agent, "---\nname: worker\ndescription: ready\n---\nRead.\n")
	mustWrite(t, hook, "invalid")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := live.ReloadDiscovery(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cached := live.Inspect(ctx)
	if cached.PromptSystem != before.PromptSystem || !reflect.DeepEqual(cached.Hooks, before.Hooks) || !reflect.DeepEqual(cached.Errors, before.Errors) {
		t.Fatal("cancelled refresh published or inspection rescanned")
	}
	report, err = live.ReloadDiscovery(ctx)
	if err != nil || report.Agents != initial.Agents+1 || report.Hooks != initial.Hooks || !strings.Contains(strings.Join(report.Diagnostics, " "), "never.md") {
		t.Fatalf("invalid hook retained or agent not repaired: %+v %v", report, err)
	}
	for _, path := range []string{hook, agent, skill, nested} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	report, err = live.ReloadDiscovery(ctx)
	if err != nil || report.Agents != initial.Agents || report.Hooks != initial.Hooks || report.Skills != initial.Skills || report.NestedInstructions != 0 || len(report.Diagnostics) != 0 {
		t.Fatalf("deleted entries retained: %+v %v", report, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) || len(provider.requests) != 0 {
		t.Fatalf("discovery executed work: marker=%v requests=%d", err, len(provider.requests))
	}
	if !strings.Contains(live.Inspect(ctx).PromptSystem, "root-marker-beta") {
		t.Fatal("missing updated root")
	}
	if err := live.RunTurn(ctx, "reply"); err != nil {
		t.Fatal(err)
	}
	for _, m := range provider.requests[0].Messages {
		if strings.Contains(m.Content, "root-marker-beta") {
			return
		}
	}
	t.Fatal("next turn did not use refreshed instructions")
}

func TestReloadDiscoveryAdmission(t *testing.T) {
	live := reservationRunner(t, &requestRecordingProvider{})
	ctx := t.Context()
	r, err := live.ReserveRuntime()
	if err != nil {
		t.Fatal(err)
	}
	_, err = live.ReloadDiscovery(ctx)
	r.Release()
	if !errors.Is(err, engine.ErrRuntimeBusy) {
		t.Fatal(err)
	}
	live.QueueAppend("preserve me")
	if _, err := live.ReloadDiscovery(ctx); !errors.Is(err, engine.ErrRuntimeBusy) || len(live.QueueSnapshot()) != 1 {
		t.Fatalf("queued: %v", err)
	}
	if err := live.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := live.ReloadDiscovery(ctx); !errors.Is(err, engine.ErrRuntimeClosed) {
		t.Fatalf("closed: %v", err)
	}
}
