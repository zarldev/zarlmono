package chat_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func TestSyncedNameUpgradesFallbacksAndExistingSenders(t *testing.T) {
	b := chat.NewBook()
	id := "whatsapp:123@lid"
	b.RestoreConversation(chat.Conversation{ID: id, Name: id})
	b.Put(chat.Message{ID: "1", ChatID: id, SenderID: id, Sender: "123", Text: "hi", At: time.Now()}, "", false, false)
	b.Name(id, "Alice")
	b.SenderName(id, "Alice")
	if got := b.Snapshot().Chats[0].Name; got != "Alice" {
		t.Fatal(got)
	}
	if got := b.Messages(id)[0].Sender; got != "Alice" {
		t.Fatal(got)
	}
	b.Put(chat.Message{ID: "2", ChatID: id, SenderID: id, Sender: "Alice", Text: "hello", At: time.Now()}, "Alice Updated", false, false)
	if got := b.Snapshot().Chats[0].Name; got != "Alice Updated" {
		t.Fatal("name stuck", got)
	}
	b.Put(chat.Message{ID: "3", ChatID: id, Text: "outgoing", Mine: true, At: time.Now()}, "", false, false)
	if got := b.Snapshot().Chats[0].Name; got != "Alice Updated" {
		t.Fatal("empty name downgraded saved name")
	}
}
