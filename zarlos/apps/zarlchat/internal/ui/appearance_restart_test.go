package ui_test

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/appearance"
)

func TestSavedThemeSurvivesRestartWithExplicitWorkspace(t *testing.T) {
	ctx := t.Context()
	workspace := t.TempDir()
	path := filepath.Join(t.TempDir(), "appearance.db")
	store := appearance.New(path)
	if err := store.Set(ctx, appearance.Global(), "retro-amber"); err != nil {
		t.Fatal(err)
	}
	m := ui.New(ctx, chat.NewDemo(), ui.Options{Demo: true, Appearance: store, Workspace: workspace})
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	key(m, tea.KeyDown, "")

	selected := ""
	for _, line := range strings.Split(plain(m), "\n") {
		if label, ok := strings.CutPrefix(strings.TrimSpace(line), "selected: "); ok {
			selected = label
		}
	}
	if selected == "" || selected == "retro-amber" {
		t.Fatalf("theme preview was not changed: %q", selected)
	}
	key(m, tea.KeyEnter, "")
	m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})

	// A desktop terminal may inherit a different cwd on the next launch. An
	// explicit --workspace must still identify the same saved override.
	t.Chdir(t.TempDir())
	restarted := ui.New(ctx, chat.NewDemo(), ui.Options{
		Demo: true, Appearance: appearance.New(path), Workspace: workspace,
	})
	restarted.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if want := "effective: " + selected + " (workspace)"; !strings.Contains(plain(restarted), want) {
		t.Fatalf("restart lost committed theme %q:\n%s", selected, plain(restarted))
	}
	key(restarted, tea.KeyEsc, "")

	// A genuinely different workspace intentionally inherits its own choice;
	// retaining the desktop theme must not flatten the override hierarchy.
	other := ui.New(ctx, chat.NewDemo(), ui.Options{
		Demo: true, Appearance: appearance.New(path), Workspace: t.TempDir(),
	})
	other.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if !strings.Contains(plain(other), "effective: retro-amber (global)") {
		t.Fatalf("workspace override leaked into another workspace:\n%s", plain(other))
	}
}
