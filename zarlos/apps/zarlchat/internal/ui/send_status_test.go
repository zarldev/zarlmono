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

// sendStatusBackend keeps the demo's real conversations while choosing the send outcome.
type sendStatusBackend struct {
	*chat.Demo
	sendErr error
}

func (b *sendStatusBackend) Send(ctx context.Context, id, draft string) error {
	if b.sendErr != nil {
		return b.sendErr
	}
	return b.Demo.Send(ctx, id, draft)
}

func statusKey(m *ui.Model, code rune, text string) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: text})
	return cmd
}

func submitStatusDraft(t *testing.T, m *ui.Model, draft string) {
	t.Helper()
	for _, r := range draft {
		statusKey(m, r, string(r))
	}
	cmd := statusKey(m, tea.KeyEnter, "")
	if cmd == nil {
		t.Fatal("send command missing")
	}
	m.Update(cmd())
}

func TestSuccessfulSendClearsStatusWithoutToast(t *testing.T) {
	backend := &sendStatusBackend{Demo: chat.NewDemo()}
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	statusKey(m, tea.KeyTab, "")
	statusKey(m, tea.KeyEnter, "")
	submitStatusDraft(t, m, "hello")
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	row := rows[len(rows)-1]
	if row != strings.Repeat(" ", 99)+"◇" {
		t.Fatalf("successful send left a status message: %q", row)
	}
	backend.sendErr = errors.New("send outcome uncertain")
	submitStatusDraft(t, m, "again")
	rows = strings.Split(ansi.Strip(m.View().Content), "\n")
	row = rows[len(rows)-1]
	if !strings.Contains(row, "send outcome uncertain") || !strings.HasSuffix(row, " ◇") {
		t.Fatalf("send error lost or indicator displaced: %q", row)
	}
}
