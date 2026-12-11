package chat_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func TestBookDeduplicatesAndPreservesReceipts(t *testing.T) {
	b := chat.NewBook()
	m := chat.Message{ID: "one", ChatID: "whatsapp:a", Text: "hello", Mine: true, At: time.Now(), Status: "sent"}
	b.Put(m, "Alex", false, true)
	b.Receipt(m.ChatID, m.ID, "read")
	b.Receipt(m.ChatID, m.ID, "delivered")
	b.Put(m, "Alex", false, true)
	got := b.Messages(m.ChatID)
	if len(got) != 1 || got[0].Status != "read" {
		t.Fatalf("%+v", got)
	}
	got[0].Text = "mutated"
	if b.Messages(m.ChatID)[0].Text != "hello" {
		t.Fatal("snapshot aliases book")
	}
	m.ID = "incoming"
	m.Mine = false
	b.Put(m, "Alex", false, true)
	b.Put(m, "Alex", false, true)
	if b.Snapshot().Chats[0].Unread != 1 {
		t.Fatal("duplicate unread")
	}
	b.Read(m.ChatID)
	if b.Snapshot().Chats[0].Unread != 0 {
		t.Fatal("read")
	}
}
func TestBookBoundsAndOrder(t *testing.T) {
	b := chat.NewBook()
	now := time.Now()
	for i := range 120 {
		b.Put(chat.Message{ID: strconv.Itoa(i), ChatID: "whatsapp:a", At: now.Add(time.Duration(i) * time.Second)}, "A", false, false)
	}
	if got := b.Messages("whatsapp:a"); len(got) != 100 || got[0].ID != "20" {
		t.Fatal("message bounds")
	}
	for i := range 80 {
		b.Put(chat.Message{ID: "one", ChatID: strconv.Itoa(i), At: now.Add(time.Duration(i) * time.Hour)}, "B", false, false)
	}
	if len(b.Snapshot().Chats) != 64 {
		t.Fatal("chat bounds")
	}
}
func TestSafeAndConcurrentSnapshots(t *testing.T) {
	safe := chat.Safe("hello\x1b]52;c;payload\a\r\u202eworld\n🙂")
	if strings.ContainsAny(safe, "\x1b\a\r\u202e") || !strings.Contains(safe, "\n🙂") {
		t.Fatalf("unsafe %q", safe)
	}
	if len([]rune(chat.Safe(strings.Repeat("界", 9000)))) != 8001 {
		t.Fatal("limit")
	}
	b := chat.NewBook()
	var wg sync.WaitGroup
	for n := range 4 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for i := range 100 {
				b.Put(chat.Message{ID: strconv.Itoa(n) + strconv.Itoa(i), ChatID: "a", Text: "hi", At: time.Now()}, "A", false, true)
				_ = b.Snapshot()
				_ = b.Messages("a")
				b.Read("a")
			}
		}(n)
	}
	wg.Wait()
}
