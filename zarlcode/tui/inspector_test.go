package tui_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/db"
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
	if !strings.Contains(view, "manifest · all") || !strings.Contains(view, "schema") || !strings.Contains(view, "preview roster JSON:") {
		t.Fatal("manifest did not open")
	}
	for range 4 {
		ui.Update(tea.KeyPressMsg{Code: 'f'})
	}
	view = ansi.Strip(ui.View().Content)
	for _, want := range []string{
		"serial calls · 3/",
		"bash · direct advertised, nested eligible, single call, ordered call_many, serial, nested root only",
		"edit · direct advertised, nested eligible, single call, no batch, serial, nested root only",
		"write · direct advertised, nested eligible, single call, no batch, serial, nested root only",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("serial filter missing %q:\n%s", want, view)
		}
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

func TestInspectorResolvedEligibilityLabels(t *testing.T) {
	for _, plan := range []bool{false, true} {
		name := "Build"
		if plan {
			name = "Plan"
		}
		t.Run(name, func(t *testing.T) {
			ws, err := code.NewWorkspace(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Error(err)
				}
			})
			live := engine.NewLiveRunner(nil, ws, "fixture", engine.WithProgramForegroundBash(),
				engine.WithToolOutputSink(&engine.ToolOutputSink{Store: store}),
				engine.WithDurableProgramResults(func(context.Context) (string, error) { return "fixture-v1", nil }))
			t.Cleanup(func() {
				if err := live.Close(context.WithoutCancel(t.Context())); err != nil {
					t.Error(err)
				}
			})
			live.SetPlanMode(plan)
			ui := tui.New()
			ui.SetWorkspace(ws.Root(), "")
			ui.SetLiveRunner(live)
			ui.Update(tea.WindowSizeMsg{Width: 240, Height: 110})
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
			view := ansi.Strip(ui.View().Content)
			for _, want := range []string{"advertised", "Plan blocked", "preview roster JSON:", "before provider conversion", "last request: none recorded", "program · direct advertised, not nested", "bash · direct advertised, nested eligible, single call, ordered call_many, serial, nested root only"} {
				if !strings.Contains(view, want) {
					t.Errorf("primary tools missing %q:\n%s", want, view)
				}
			}
			if strings.Contains(view, "(hidden)") || strings.Contains(view, "available") {
				t.Errorf("primary tools conflates advertisement and permission:\n%s", view)
			}
			if plan && !strings.Contains(view, "root only, Plan blocked") {
				t.Errorf("Plan does not label advertised bash as blocked:\n%s", view)
			}
			ui.Update(tea.KeyPressMsg{Code: 'm'})
			view = ansi.Strip(ui.View().Content)
			for _, want := range []string{"read · not direct, nested eligible, single call, batch eligible", "Eligibility is not permission", "Historical lookup does not grant execution, reuse, or replay"} {
				if !strings.Contains(view, want) {
					t.Errorf("manifest missing %q:\n%s", want, view)
				}
			}
			for range 9 {
				ui.Update(tea.KeyPressMsg{Code: 'f'})
			}
			view = ansi.Strip(ui.View().Content)
			if !strings.Contains(view, "manifest · history") || !strings.Contains(view, "root only, historical lookup") {
				t.Errorf("history filter missing receipt labels:\n%s", view)
			}
		})
	}
}
