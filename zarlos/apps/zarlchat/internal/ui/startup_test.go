package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

type resumeSpy struct {
	*chat.Demo
	resumes, links int
}

func (s *resumeSpy) Resume(context.Context) error {
	s.resumes++
	s.SetConnection("Connected", "", true, false)
	return nil
}
func (s *resumeSpy) Connect(context.Context) error { s.links++; return nil }
func TestStartupResumesInsteadOfRequiringConnectKey(t *testing.T) {
	source := &resumeSpy{Demo: chat.NewDemo()}
	source.SetConnection("Disconnected", "", false, false)
	m := ui.New(t.Context(), source, ui.Options{AutoConnect: true})
	if source.resumes != 0 || source.links != 0 {
		t.Fatal("constructor initiated connection")
	}
	command := m.Init()
	if command == nil {
		t.Fatal("startup command missing")
	}
	batch, ok := command().(tea.BatchMsg)
	if !ok {
		t.Fatal("startup did not schedule resume")
	}
	for _, cmd := range batch {
		m.Update(cmd())
	}
	if source.resumes != 1 || source.links != 0 {
		t.Fatalf("resumes=%d fresh links=%d", source.resumes, source.links)
	}
	rows := strings.Split(plain(m), "\n")
	if !strings.HasSuffix(rows[len(rows)-1], "●") {
		t.Fatal("startup connection icon not shown")
	}
}
func TestNoPrivacyOrEmptyHistoryPlaceholders(t *testing.T) {
	book := chat.NewBook()
	book.RestoreConversation(chat.Conversation{ID: "whatsapp:alice", Name: "Alice"})
	m := ui.New(t.Context(), &chat.Demo{Book: book}, ui.Options{})
	rendered := strings.ToLower(plain(m))
	for _, unwanted := range []string{"local unread counts", "text stays in memory", "no read receipts", "no messages retained", "no messages on this device", "history is session-only", "history depends"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatal("unwanted placeholder:", unwanted)
		}
	}
}
