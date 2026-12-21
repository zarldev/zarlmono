package tui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"context"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestInspectorOpensWithDocumentedShortcut(t *testing.T) {
	ui := tui.New()
	model, _ := ui.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	ui = model.(*tui.UI)
	model, _ = ui.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'o'})
	ui = model.(*tui.UI)
	out := ansi.Strip(ui.View().Content)
	for _, want := range []string{"inspector", "tools", "prompt", "runtime", "processes", "mcp"} {
		if !strings.Contains(out, want) {
			t.Fatalf("inspector missing %q:\n%s", want, out)
		}
	}
}

func TestInspectorManifestFilters(t *testing.T) {
	ws, err := code.NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	live := engine.NewLiveRunner(nil, ws, "fixture", engine.WithProgramForegroundBash())
	t.Cleanup(func() {
		if err := live.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	ui := tui.New()
	ui.SetWorkspace(ws.Root(), "")
	ui.SetLiveRunner(live)
	ui.Update(tea.WindowSizeMsg{Width: 180, Height: 60})
	_, load := ui.Update(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'o'})
	if load == nil {
		t.Fatal("missing snapshot load")
	}
	msg := load()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, cmd := range batch {
			ui.Update(cmd())
		}
	} else {
		ui.Update(msg)
	}
	ui.Update(tea.KeyPressMsg{Code: 'm'})
	view := ansi.Strip(ui.View().Content)
	if !strings.Contains(view, "manifest · all") || !strings.Contains(view, "schema") {
		t.Fatal("manifest did not open")
	}
	for range 4 {
		ui.Update(tea.KeyPressMsg{Code: 'f'})
	}
	view = ansi.Strip(ui.View().Content)
	if !strings.Contains(view, "sequential calls · 1/") || !strings.Contains(view, "bash · direct, nested, single, serial") {
		t.Fatalf("incorrect sequential filter: %.420s", view)
	}
}

func TestEventRingRetainsNewestEntries(t *testing.T) {
	ring := tui.NewEventRing(2)
	ring.Add(tui.EventRingEntry{Kind: "a"})
	ring.Add(tui.EventRingEntry{Kind: "b"})
	ring.Add(tui.EventRingEntry{Kind: "c"})
	got := ring.Snapshot()
	if len(got) != 2 || got[0].Kind != "b" || got[1].Kind != "c" {
		t.Fatalf("snapshot = %#v", got)
	}
}
