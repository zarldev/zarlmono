package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestConversationPhotosStayAboveSelectionSeparator(t *testing.T) {
	for _, size := range [][2]int{{40, 16}, {80, 31}, {100, 31}, {160, 45}, {160, 46}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			backend := chat.NewDemo()
			for i := range 18 {
				id := fmt.Sprintf("fixture:%02d", i)
				backend.Put(chat.Message{ID: id, ChatID: id, Sender: "person", Text: "preview", At: time.Now().Add(-time.Duration(i+1) * time.Minute)}, fmt.Sprintf("person %02d", i), false, false)
			}
			m := ui.New(t.Context(), backend, ui.Options{Demo: true})
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			rows := strings.Split(ansi.Strip(m.View().Content), "\n")
			divider := len(rows) - 6
			if rows[divider] != strings.Repeat("─", size[0]) {
				t.Fatal("text separator is not intact")
			}
			for _, row := range rows[divider+1 : len(rows)-3] {
				if strings.Contains(row, "person ") && !strings.Contains(row, "person 00") {
					t.Fatalf("sidebar conversation leaked into selection panel: %q", row)
				}
			}
		})
	}
}
