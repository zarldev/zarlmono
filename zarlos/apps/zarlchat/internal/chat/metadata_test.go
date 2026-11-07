package chat_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func TestRestoredMetadataDoesNotInventHistory(t *testing.T) {
	b := chat.NewBook()
	b.RestoreConversation(chat.Conversation{ID: "whatsapp:a", Name: "Alex\x1b\nName", Unread: 77, Preview: "must not restore content", Private: true})
	s := b.Snapshot()
	if len(s.Chats) != 1 || s.Chats[0].Unread != 0 || strings.Contains(s.Chats[0].Preview, "content") || len(b.Messages("whatsapp:a")) != 0 || !s.Chats[0].Private {
		t.Fatalf("%+v", s)
	}
	b.Put(chat.Message{ID: "1", ChatID: "whatsapp:a", Text: "new content", At: time.Now()}, "", false, true)
	b.RestoreConversation(chat.Conversation{ID: "whatsapp:a", Name: "old"})
	if b.Snapshot().Chats[0].Preview != "new content" {
		t.Fatal("restore replaced live view")
	}
}
func TestPrivateAndRevokedContentCannotBeReplayed(t *testing.T) {
	for _, kind := range []string{"private", "image"} {
		b := chat.NewBook()
		m := chat.Message{ID: "1", ChatID: "whatsapp:a", Text: "original", Kind: kind, Image: kind == "image", At: time.Now()}
		b.Put(m, "Alex", false, false)
		if kind == "image" {
			b.Remove(m.ChatID, m.ID)
		}
		m.Text = "replayed"
		m.Kind = "image"
		m.Image = true
		b.Put(m, "Alex", false, false)
		if b.Messages(m.ChatID)[0].Text == "replayed" {
			t.Fatal("private content restored")
		}
	}
}
