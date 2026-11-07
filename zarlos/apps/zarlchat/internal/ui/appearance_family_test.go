package ui_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/appearance"
)

func TestInheritedAppearanceAndPickerLifecycle(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "appearance.db")
	store := appearance.New(path)
	workspace := t.TempDir()
	if err := store.Set(ctx, appearance.Global(), "terminal-green"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(ctx, appearance.App("zarlchat"), "ansi-bbs"); err != nil {
		t.Fatal(err)
	}
	m := ui.New(ctx, chat.NewDemo(), ui.Options{Demo: true, Appearance: store, Workspace: workspace})
	view := m.View().Content
	if !strings.Contains(view, "conversations") {
		t.Fatal("chat view absent")
	}
	// App override wins over the global family preference.
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	panel := ansi.Strip(m.View().Content)
	if !strings.Contains(panel, "effective: ansi-bbs (app)") || !strings.Contains(panel, "target: workspace") {
		t.Fatalf("scope report: %s", panel)
	}
	key(m, tea.KeyDown, "")
	key(m, tea.KeyEsc, "")
	if m.View().Content != view {
		t.Fatal("cancel did not restore exact original view")
	}
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	key(m, tea.KeyEnter, "") // Save current palette as workspace override.
	choice, err := store.Resolve(ctx, "zarlchat", workspace)
	if err != nil || choice.Scope != "workspace" {
		t.Fatalf("workspace save: %+v %v", choice, err)
	}
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	key(m, 'r', "r") // Inherit from app again.
	choice, err = store.Resolve(ctx, "zarlchat", workspace)
	if err != nil || choice.Scope != "app" || choice.Name != "ansi-bbs" {
		t.Fatalf("inherit: %+v %v", choice, err)
	}
}

func TestSelectedConversationSpansWholeRowsAndFramedLogo(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	lines := strings.Split(m.View().Content, "\n")
	if strings.TrimSpace(ansi.Strip(lines[0])) != "" {
		t.Fatal("logo lacks leading spacing")
	}
	if !strings.Contains(ansi.Strip(lines[1]), "_") {
		t.Fatal("original logo missing")
	}
	if !strings.Contains(ansi.Strip(lines[11]), "─") {
		t.Fatal("logo framing divider missing")
	}
	selected := lines[14]
	if !strings.Contains(ansi.Strip(selected), "Alex") || !strings.Contains(selected, "\x1b[48;2;") {
		t.Fatal("selected row lacks full theme surface")
	}
	if !strings.Contains(lines[15], "\x1b[48;2;") {
		t.Fatal("selected preview row lacks theme surface")
	}
}
