package tui_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/db"
)

func localDraftPicker(t *testing.T) (*tui.UI, *db.Store) {
	t.Helper()
	root := t.TempDir()
	store, err := db.Open(t.Context(), filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.SaveSession(t.Context(), db.SessionRecord{
		ID: "local", Workspace: root, Label: "Old", PendingJSON: []byte(`"draft"`),
	}); err != nil {
		t.Fatal(err)
	}
	ui := tui.New()
	ui.SetSettings(engine.NewSettings(store, nil, nil, root))
	ui.ActivateIntro(t.Context())
	ui.Update(tea.WindowSizeMsg{Width: 180, Height: 40})
	return ui, store
}

func TestSessionPickerRenamePreservesPromptAndCursor(t *testing.T) {
	for _, tc := range []struct {
		name      string
		exit      tea.KeyPressMsg
		wantLabel string
		atPrompt  bool
	}{
		{"save", tea.KeyPressMsg{Code: tea.KeyEnter}, "Ol名 字d", false},
		{"cancel", tea.KeyPressMsg{Code: tea.KeyEscape}, "Old", false},
		{"tab", tea.KeyPressMsg{Code: tea.KeyTab}, "Old", true},
		{"shift-tab", tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, "Old", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui, store := localDraftPicker(t)
			ui.Update(tea.PasteMsg{Content: "ab"})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			ui.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			ui.Update(tea.PasteMsg{Content: "名\r\n字"})
			if got := ui.IntroPrompt(); got != "ab" {
				t.Fatalf("prompt during rename = %q, want ab", got)
			}
			_, cmd := ui.Update(tc.exit)
			if tc.exit.Code == tea.KeyEnter {
				if cmd == nil {
					t.Fatal("saving rename returned no command")
				}
				ui.Update(cmd())
			} else if cmd != nil {
				t.Fatal("cancel dispatched a command")
			}
			if !tc.atPrompt {
				ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			}
			ui.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			ui.Update(tea.PasteMsg{Content: "y"})
			if got := ui.IntroPrompt(); got != "axyb" {
				t.Fatalf("prompt after rename = %q, want axyb", got)
			}
			ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // Do not run provider commands.
			if got := ui.IntroPrompt(); got != "" {
				t.Fatalf("Enter left the fresh prompt open: %q", got)
			}
			record, err := store.GetSession(t.Context(), "local")
			if err != nil {
				t.Fatal(err)
			}
			if record.Label != tc.wantLabel {
				t.Fatalf("saved label = %q, want %q", record.Label, tc.wantLabel)
			}
		})
	}
}

func TestSessionPickerTabLeavesSearch(t *testing.T) {
	for _, query := range []string{"Old", "no-matches"} {
		t.Run(query, func(t *testing.T) {
			ui, _ := localDraftPicker(t)
			ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
			ui.Update(tea.PasteMsg{Content: query})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
			if out := ansi.Strip(ui.View().Content); strings.Contains(out, "search sessions:") || !strings.Contains(out, "Old") {
				t.Fatalf("tab left a search filter active:\n%s", out)
			}
			ui.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			ui.Update(tea.PasteMsg{Content: "yz"})
			if got := ui.IntroPrompt(); got != "xyz" {
				t.Fatalf("prompt after search = %q, want xyz", got)
			}
			ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if got := ui.IntroPrompt(); got != "" {
				t.Fatalf("Enter left the fresh prompt open: %q", got)
			}
		})
	}
}

func TestSessionPickerWorkspaceHintFollowsSelectionWithoutHidingStoreError(t *testing.T) {
	ui, store := localDraftPicker(t)
	ctx := t.Context()
	if err := store.SaveSession(ctx, db.SessionRecord{
		ID: "foreign", Workspace: t.TempDir(), Label: "Other draft", PendingJSON: []byte(`"draft"`),
	}); err != nil {
		t.Fatal(err)
	}
	ui.ActivateIntro(ctx)
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	ui.Update(tea.PasteMsg{Content: "Old"})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEscape}) // Keep the selected local result.
	if _, err := store.DB().ExecContext(ctx, `CREATE TRIGGER reject_pin BEFORE UPDATE OF pinned ON sessions
		BEGIN SELECT RAISE(ABORT, 'pin storage unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	_, cmd := ui.Update(tea.KeyPressMsg{Code: 'p'})
	if cmd == nil {
		t.Fatal("expected a local pin attempt")
	}
	ui.Update(cmd())
	check := func(wantHint bool) {
		t.Helper()
		out := ansi.Strip(ui.View().Content)
		if !strings.Contains(out, "pin storage unavailable") || strings.Contains(out, "Open zarlcode from") != wantHint {
			t.Fatalf("expected storage error and workspace hint=%t:\n%s", wantHint, out)
		}
	}
	check(false)
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	ui.Update(tea.PasteMsg{Content: "Other draft"})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	ui.Update(tea.KeyPressMsg{Code: 'p'})
	check(true)
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	ui.Update(tea.PasteMsg{Content: "Other draft"})
	check(true)
	ui.Update(tea.PasteMsg{Content: "!"}) // No results, then back to the same row.
	check(false)
	ui.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	check(false)
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	ui.Update(tea.KeyPressMsg{Code: 'p'})
	check(true)
	// Exercise both ends without depending on timestamp ordering.
	ui.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	check(false)
}
