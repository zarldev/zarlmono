package tui_test

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestSessionPickerStaleDeletePreservesNewerDraft(t *testing.T) {
	ui, store := localDraftPicker(t)
	ctx := t.Context()
	record, err := store.GetSession(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	writer, err := db.Open(ctx, filepath.Join(record.Workspace, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	record.PendingJSON = []byte(`"updated while confirmation open"`)
	if err := writer.SaveSessionDraft(ctx, record); err != nil {
		t.Fatal(err)
	}
	confirm := func() {
		t.Helper()
		_, cmd := ui.Update(tea.KeyPressMsg{Code: 'y'})
		if cmd == nil {
			t.Fatal("missing confirmed delete command")
		}
		ui.Update(cmd())
	}
	confirm()
	got, err := writer.GetSession(ctx, record.ID)
	if err != nil || !bytes.Equal(got.PendingJSON, record.PendingJSON) {
		t.Fatalf("stale confirmation did not preserve the newer draft: err=%v", err)
	}
	if out := ansi.Strip(ui.View().Content); !strings.Contains(out, "Nothing was deleted") {
		t.Fatalf("no visible conflict notice:\n%s", out)
	}
	// Reopen confirmation after explicitly reviewing the refreshed list.
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	confirm()
	if _, err := writer.GetSession(ctx, record.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected fresh confirmation to delete the unchanged row, got %v", err)
	}
}

func TestSessionPickerPendingDeleteKeepsSelectedSession(t *testing.T) {
	ui, store := localDraftPicker(t)
	ctx := t.Context()
	local, err := store.GetSession(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"B", "A"} {
		if err := store.SaveSession(ctx, db.SessionRecord{ID: id, Workspace: local.Workspace, Label: id, PendingJSON: []byte(`"draft"`)}); err != nil {
			t.Fatal(err)
		}
		if err := store.SetSessionPinned(ctx, id, true, time.Unix(int64(i+1), 0)); err != nil {
			t.Fatal(err)
		}
	}
	ui.ActivateIntro(ctx) // Pinned A, pinned B, then the unpinned local draft.
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	_, remove := ui.Update(tea.KeyPressMsg{Code: 'y'})
	if remove == nil {
		t.Fatal("expected confirmed delete command")
	}
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	ui.Update(remove())
	if _, err := store.GetSession(ctx, "A"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected A to have been deleted, got %v", err)
	}
	_, togglePin := ui.Update(tea.KeyPressMsg{Code: 'p'})
	if togglePin == nil {
		t.Fatal("expected B's pin command")
	}
	ui.Update(togglePin())
	b, err := store.GetSession(ctx, "B")
	if err != nil || b.Pinned {
		t.Fatalf("next action did not unpin B: pinned=%t err=%v", b.Pinned, err)
	}
}

func TestSessionPickerBlockedSetupAllowsOnlyMetadataRename(t *testing.T) {
	ui, store := localDraftPicker(t)
	ui.SetOnboarding("no provider", true)
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	ui.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if out := ansi.Strip(ui.View().Content); !strings.Contains(out, "enter save name") {
		t.Fatalf("no save affordance in rename mode:\n%s", out)
	}
	ui.Update(tea.PasteMsg{Content: " Revised"})
	_, save := ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if save == nil {
		t.Fatal("provider setup blocked a local rename")
	}
	ui.Update(save())
	record, err := store.GetSession(t.Context(), "local")
	if err != nil || record.Label != "Old Revised" {
		t.Fatalf("saved label = %q, err=%v", record.Label, err)
	}
	// The updated label must be searchable without reopening the picker.
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	ui.Update(tea.PasteMsg{Content: "REVISED"})
	if out := ansi.Strip(ui.View().Content); !strings.Contains(out, "Old Revised") {
		t.Fatalf("renamed session missing from results:\n%s", out)
	}
	for _, focus := range []string{"resume", "fresh prompt"} {
		if focus == "fresh prompt" {
			ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		}
		_, cmd := ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd != nil || !strings.Contains(ansi.Strip(ui.View().Content), "configure a usable provider before starting") {
			t.Fatalf("setup did not block %s", focus)
		}
	}
}

func TestSessionPickerRenameWindowFollowsCaretOnResize(t *testing.T) {
	ui, store := localDraftPicker(t)
	ui.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	suffix := strings.Repeat("東京", 25) + "xyz"
	ui.Update(tea.PasteMsg{Content: suffix})
	for _, width := range []int{80, 54, 120} {
		ui.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		for _, tc := range []struct {
			key     rune
			visible string
		}{{tea.KeyEnd, "xyz▏"}, {tea.KeyLeft, "xy▏"}, {tea.KeyHome, "▏Old東京"}} {
			ui.Update(tea.KeyPressMsg{Code: tc.key})
			out := ansi.Strip(ui.View().Content)
			if !strings.Contains(out, tc.visible) || !strings.Contains(out, "Draft") {
				t.Fatalf("width %d: expected %q and Draft metadata:\n%s", width, tc.visible, out)
			}
		}
	}
	_, save := ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if save == nil {
		t.Fatal("expected rename command")
	}
	ui.Update(save())
	record, err := store.GetSession(t.Context(), "local")
	if err != nil || record.Label != "Old"+suffix {
		t.Fatalf("full label not saved: %q, err=%v", record.Label, err)
	}
}
