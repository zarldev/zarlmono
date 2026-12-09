package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestTimelineSelectionSurvivesComposerFocusASCII(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true, ASCII: true, NoImages: true})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	key(m, tea.KeyTab, "") // timeline
	before := ansi.Strip(m.View().Content)
	key(m, tea.KeyEnter, "") // composer
	after := ansi.Strip(m.View().Content)
	if !strings.Contains(before, "> ") || !strings.Contains(after, "> ") {
		t.Fatalf("timeline marker lost on focus transfer: before=%q after=%q", before, after)
	}
}

func TestPaneFocusRemainsExplicitWithoutColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m, _ := wheelFixture(t, 100, 30)
	if !strings.Contains(plain(m), "conversations [active]") || strings.Contains(plain(m), "messages [active]") {
		t.Fatal("initial pane focus is ambiguous without color")
	}
	key(m, tea.KeyTab, "")
	if !strings.Contains(plain(m), "messages [active]") || strings.Contains(plain(m), "conversations [active]") {
		t.Fatal("active pane label did not follow keyboard focus")
	}
	if strings.Contains(m.View().Content, "\x1b[48;") {
		t.Fatal("focus styling ignored NO_COLOR")
	}
}
