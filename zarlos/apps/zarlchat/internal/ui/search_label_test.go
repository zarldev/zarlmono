package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestSearchLabelPreservesFilterCaseAndGeometry(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	key(m, '/', "/")
	text(m, "AlEx")
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(ansi.Strip(m.View().Content), "\n")
		if len(lines) != size[1] || !strings.Contains(strings.Join(lines, "\n"), " / AlEx") {
			t.Fatalf("search label or height lost at %v", size)
		}
		var headings int
		for _, line := range lines[:len(lines)-3] {
			if strings.Contains(line, " / AlEx") {
				headings++
				if strings.Contains(line, "─") || strings.Contains(line, "[ / AlEx]") {
					t.Fatalf("filter heading regained redundant rule at %v: %q", size, line)
				}
			}
		}
		if size[0] >= 76 && headings != 1 {
			t.Fatalf("expected one plain filter label at %v, got %d", size, headings)
		}
		for _, line := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("view overflow at %v: %q", size, line)
			}
		}
	}
}
