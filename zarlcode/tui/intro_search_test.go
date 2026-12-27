package tui_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestSavedSessionSearchAcceptsLetterP(t *testing.T) {
	ctx := t.Context()
	workspace := t.TempDir()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.UpdateActiveTranscript(ctx, db.TranscriptUpdate{
		SessionID: "session-1", Workspace: workspace, Label: "parser cleanup", Revision: 1, CreatedAt: time.Now(),
		Entries: []db.TranscriptEntry{{Sequence: 1, EntryID: "e1", Kind: "user_message", PayloadJSON: []byte(`{"Text":"prompt"}`), Revision: 1}},
	}); err != nil {
		t.Fatalf("save session: %v", err)
	}

	ui := tui.New()
	ui.SetSettings(engine.NewSettings(store, nil, nil, workspace))
	ui.ActivateIntro(ctx)
	var model tea.Model = ui
	model, _ = model.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	model, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model, _ = model.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	model, _ = model.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})

	out := ansi.Strip(model.View().Content)
	if !strings.Contains(out, "search sessions: p") {
		t.Fatalf("search did not accept letter p:\n%s", out)
	}
	if strings.Contains(out, "★ parser cleanup") {
		t.Fatalf("typing p in search unexpectedly pinned the session:\n%s", out)
	}
}

func TestSessionPickerSearchesAllWorkspacesAndRestrictsManagement(t *testing.T) {
	ctx := t.Context()
	local := filepath.Join(t.TempDir(), "current-project")
	foreign := filepath.Join(t.TempDir(), "other-project")
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, session := range []struct{ id, workspace, label string }{
		{"local", local, "Local review"},
		{"foreign", foreign, "Foreign review"},
	} {
		if err := store.UpdateActiveTranscript(ctx, db.TranscriptUpdate{
			SessionID: session.id, Workspace: session.workspace, Label: session.label, Revision: 1, CreatedAt: time.Now(),
			Entries: []db.TranscriptEntry{{Sequence: 1, EntryID: "entry", Kind: "user_message", PayloadJSON: []byte(`{"Text":"prompt"}`), Revision: 1}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetSessionPinned(ctx, "foreign", true, time.Now()); err != nil {
		t.Fatal(err)
	}

	ui := tui.New()
	ui.SetSettings(engine.NewSettings(store, nil, nil, local))
	ui.ActivateIntro(ctx)
	ui.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	view := func() string { return ansi.Strip(ui.View().Content) }
	if out := view(); !strings.Contains(out, "Local review") || !strings.Contains(out, "Foreign review") || !strings.Contains(out, "other-project") {
		t.Fatalf("picker did not show sessions and workspace across directories:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if out := view(); !strings.Contains(out, "enter continue as a copy here") || strings.Contains(out, "enter resume") || strings.Contains(out, "inspect/recover") || strings.Contains(out, "ctrl+n rename") || strings.Contains(out, "p unpin") {
		t.Fatalf("foreign selection advertised local controls:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if out := view(); !strings.Contains(out, "enter resume") || !strings.Contains(out, "p pin") || !strings.Contains(out, "v inspect/recover") || !strings.Contains(out, "ctrl+n rename") {
		t.Fatalf("local selection did not restore its controls:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	for _, key := range []tea.KeyPressMsg{{Code: 'p'}, {Code: 'n', Mod: tea.ModCtrl}, {Code: 'v'}, {Code: tea.KeyDelete}} {
		_, cmd := ui.Update(key)
		if cmd != nil || !strings.Contains(view(), "Open zarlcode from") {
			t.Fatalf("foreign action %q was not blocked with workspace guidance", key.String())
		}
		ui.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "other-project" {
		ui.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if out := view(); strings.Contains(out, "Local review") || !strings.Contains(out, "Foreign review") {
		t.Fatalf("search did not match by original workspace:\n%s", out)
	}
	if out := view(); !strings.Contains(out, "enter continue as a copy here") || !strings.Contains(out, "esc end search") || strings.Contains(out, "/ search") || strings.Contains(out, "enter resume") {
		t.Fatalf("foreign search result advertised unavailable controls:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if out := view(); !strings.Contains(out, "session runtime is not ready") || !strings.Contains(out, "Foreign review") {
		t.Fatalf("missing runtime lost the selection: %s", out)
	}
}

func TestSessionPickerDoesNotTreatUnknownWorkspaceAsLocal(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.SaveSession(ctx, db.SessionRecord{
		ID: "legacy", Label: "Legacy draft", PendingJSON: []byte(`"draft"`),
	}); err != nil {
		t.Fatal(err)
	}

	ui := tui.New()
	ui.SetSettings(engine.NewSettings(store, nil, nil, ""))
	ui.ActivateIntro(ctx)
	ui.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if out := ansi.Strip(ui.View().Content); !strings.Contains(out, "Legacy draft") || !strings.Contains(out, "unknown workspace") {
		t.Fatalf("picker did not identify the workspace-less draft:\n%s", out)
	}
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if out := ansi.Strip(ui.View().Content); !strings.Contains(out, "Original workspace unknown") || strings.Contains(out, "enter resume") {
		t.Fatalf("missing unknown-workspace hint before any action:\n%s", out)
	}
	_, cmd := ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if out := ansi.Strip(ui.View().Content); cmd != nil || !strings.Contains(out, "The original workspace for this session is unknown.") {
		t.Fatalf("picker treated an unknown workspace as local:\n%s", out)
	}
}

func TestSessionPickerKeepsWorkspaceNameAndDraftVisibleOnResize(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	workspace := filepath.Join(root, "archived-workspaces", strings.Repeat("nested-", 10), "東京-project")
	store, err := db.Open(ctx, filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.SaveSession(ctx, db.SessionRecord{
		ID: "draft", Workspace: workspace, Label: "Review changes", Model: strings.Repeat("long-model-", 6),
		PendingJSON: []byte(`"draft"`),
	}); err != nil {
		t.Fatal(err)
	}

	ui := tui.New()
	ui.SetSettings(engine.NewSettings(store, nil, nil, root))
	ui.ActivateIntro(ctx)
	sessionRow := func() string {
		for row := range strings.SplitSeq(ansi.Strip(ui.View().Content), "\n") {
			if strings.Contains(row, "Review changes") {
				return row
			}
		}
		return ""
	}
	ui.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	if row := sessionRow(); !strings.Contains(row, "東京-project") || !strings.Contains(row, "Draft") || strings.Contains(row, "archived-workspaces") {
		t.Fatalf("narrow picker should show the workspace suffix and draft status: %q", row)
	}

	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "archived-workspaces" {
		ui.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if row := sessionRow(); !strings.Contains(row, "東京-project") {
		t.Fatalf("search should still match the hidden part of the workspace path: %q", row)
	}

	ui.Update(tea.WindowSizeMsg{Width: 300, Height: 40})
	if row := sessionRow(); !strings.Contains(row, workspace) || !strings.Contains(row, "Draft") {
		t.Fatalf("wide picker should show the full workspace path and draft status: %q", row)
	}
}
