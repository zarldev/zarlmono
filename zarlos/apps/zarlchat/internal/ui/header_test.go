package ui_test

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestOriginalHeaderLogoWithoutRedundantBranding(t *testing.T) {
	logo, err := os.ReadFile("logo.txt")
	if err != nil {
		t.Fatal(err)
	}
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	for _, size := range [][2]int{{160, 45}, {100, 30}, {40, 14}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := ansi.Strip(m.View().Content)
		if size[0] == 160 {
			for _, line := range strings.Split(strings.TrimRight(string(logo), "\n"), "\n") {
				if !strings.Contains(view, line) {
					t.Fatalf("original wordmark row lost: %q", line)
				}
			}
		}
		for _, redundant := range []string{"zarlchat · whatsapp", "░▒▓█ zarlchat", "▀▀▓▒░ messages"} {
			if strings.Contains(view, redundant) {
				t.Fatalf("redundant header %q at %v", redundant, size)
			}
		}
		lines := strings.Split(view, "\n")
		if !strings.HasSuffix(lines[len(lines)-1], "◇") || !strings.Contains(view, "conversations") {
			t.Fatalf("status or content lost at %v", size)
		}
	}
}
