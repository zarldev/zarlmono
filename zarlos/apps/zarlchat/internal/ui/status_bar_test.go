package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

type connectingStatusBackend struct{ *chat.Demo }

func (b *connectingStatusBackend) Connect(context.Context) error {
	b.SetConnection("Connected", "", true, false)
	return nil
}

func TestStatusBarOnlyBottomAndComposerPreserved(t *testing.T) {
	backend := &sendStatusBackend{Demo: chat.NewDemo()}
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	statusKey(m, tea.KeyTab, "")
	statusKey(m, tea.KeyEnter, "")
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		backend.sendErr = errors.New("MiXeD Error: Account Detail")
		submitStatusDraft(t, m, "send")
		rows := strings.Split(ansi.Strip(m.View().Content), "\n")
		selected := rows[len(rows)-5]
		if len(rows) != size[1] || strings.Contains(selected, "◇") || !strings.Contains(selected, "Alex") || strings.Contains(selected, "demo") {
			t.Fatalf("%v: bad selected-chat preview: %q", size, selected)
		}
		last := rows[len(rows)-1]
		if !strings.Contains(last, "MiXeD Error: Account Detail") || !strings.HasSuffix(last, " ◇") || strings.Contains(last, "Tab focus") {
			t.Fatalf("%v: %q", size, last)
		}
		if strings.TrimSpace(rows[len(rows)-3]) != "▏" || strings.Contains(strings.Join(rows[:len(rows)-1], ""), "MiXeD Error") {
			t.Fatalf("%v: status/composer overlap", size)
		}
		backend.sendErr = errors.New(strings.Repeat("Long Error ", 30))
		submitStatusDraft(t, m, "send")
		rows = strings.Split(ansi.Strip(m.View().Content), "\n")
		if ansi.StringWidth(rows[len(rows)-1]) != size[0] || !strings.HasSuffix(rows[len(rows)-1], " ◇") {
			t.Fatalf("%v: clipped status", size)
		}
	}

	connected := &connectingStatusBackend{Demo: chat.NewDemo()}
	connected.SetConnection("Disconnected", "", false, false)
	live := ui.New(t.Context(), connected, ui.Options{})
	live.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if rows := strings.Split(ansi.Strip(live.View().Content), "\n"); !strings.HasSuffix(rows[len(rows)-1], "○") || strings.Contains(rows[len(rows)-5], "○") {
		t.Fatal("disconnected indicator outside bottom-right")
	}
	statusKey(live, 'c', "c")
	cmd := statusKey(live, tea.KeyEnter, "")
	if cmd == nil {
		t.Fatal("connect command missing")
	}
	live.Update(cmd())
	if rows := strings.Split(ansi.Strip(live.View().Content), "\n"); !strings.HasSuffix(rows[len(rows)-1], "●") || strings.Contains(rows[len(rows)-5], "●") {
		t.Fatal("connected indicator outside bottom-right")
	}

	statusKey(m, 'H', "H")
	statusKey(m, ' ', " ")
	for _, r := range "Case" {
		statusKey(m, r, string(r))
	}
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	if !strings.Contains(rows[len(rows)-3], "H Case▏") {
		t.Fatal("composer draft lost")
	}
}
