package chat_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func reaction(actor, text string, stamp int64) chat.Reaction {
	return chat.Reaction{SenderID: actor, Text: text, At: time.UnixMilli(stamp)}
}

func TestReactionsReplaceRemoveAndResistOlderOrTiedReplay(t *testing.T) {
	book := chat.NewBook()
	message := chat.Message{ID: "target", ChatID: "chat", Text: "hello", At: time.Unix(100, 0)}
	book.Put(message, "Alice", false, true)
	before := book.Snapshot().Chats[0]
	book.React("chat", "target", []chat.Reaction{reaction("alice", "👍", 1000), reaction("bob", "❤️", 1000)})
	book.React("chat", "target", []chat.Reaction{reaction("alice", "😂", 2000)})
	book.React("chat", "target", []chat.Reaction{reaction("alice", "👍", 1000), reaction("alice", "", 2000)})
	book.React("chat", "target", []chat.Reaction{reaction("alice", "😂", 2000)})
	book.Put(message, "Alice", false, true) // an older target snapshot has no reactions
	got := book.Messages("chat")[0].Reactions
	want := []chat.Reaction{reaction("alice", "", 2000), reaction("bob", "❤️", 1000)}
	if !slices.Equal(got, want) {
		t.Fatalf("replay regressed reactions: %+v", got)
	}
	if after := book.Snapshot().Chats[0]; after != before {
		t.Fatalf("reaction changed conversation activity: before=%+v after=%+v", before, after)
	}
	book.React("chat", "missing", []chat.Reaction{reaction("alice", "👍", 3000)})
	if len(book.Messages("chat")) != 1 {
		t.Fatal("reaction created an ordinary message")
	}
}

func TestReactionSnapshotsOwnTheirNestedSlicesAndRedactPrivateMessages(t *testing.T) {
	book := chat.NewBook()
	input := []chat.Reaction{reaction("alice", "👍", 1000)}
	book.Put(chat.Message{ID: "target", ChatID: "chat", Reactions: input}, "Alice", false, false)
	input[0].Text = "mutated input"
	first := book.Messages("chat")
	first[0].Reactions[0].Text = "mutated snapshot"
	if got := book.Messages("chat")[0].Reactions[0].Text; got != "👍" {
		t.Fatalf("reaction slice alias escaped: %q", got)
	}
	book.Put(chat.Message{ID: "target", ChatID: "chat", Kind: "private", Reactions: input}, "Alice", false, false)
	book.React("chat", "target", []chat.Reaction{reaction("alice", "❤️", 2000)})
	if len(book.Messages("chat")[0].Reactions) != 0 {
		t.Fatal("private message retained reactions")
	}
	book.Put(chat.Message{ID: "removed", ChatID: "chat", Reactions: input}, "Alice", false, false)
	book.Remove("chat", "removed")
	if len(book.Messages("chat")[1].Reactions) != 0 {
		t.Fatal("revocation retained reactions")
	}
}

func TestReactionBoundsAndConcurrentSnapshots(t *testing.T) {
	book := chat.NewBook()
	book.Put(chat.Message{ID: "target", ChatID: "chat"}, "Alice", false, false)
	var workers sync.WaitGroup
	for n := range 4 {
		workers.Go(func() {
			for i := range 50 {
				book.React("chat", "target", []chat.Reaction{reaction(fmt.Sprintf("%03d", n*50+i), "👍", int64(n*50+i+1))})
				_ = book.Messages("chat")
			}
		})
	}
	workers.Wait()
	if got := book.Messages("chat")[0].Reactions; len(got) != chat.MaxReactions || got[0].At.UnixMilli() != 73 {
		t.Fatalf("reaction bound/order: %+v", got)
	}
}

func TestParseReactionPreservesEmojiAndRejectsUnsafeInputWithoutRemoval(t *testing.T) {
	for _, text := range []string{"👍🏽", "👩‍💻", "❤️", "🇬🇧", ""} {
		got, err := chat.ParseReaction("whatsapp:alice", text, time.UnixMilli(1000))
		if err != nil || got.Text != text {
			t.Fatalf("valid emoji %q: %+v %v", text, got, err)
		}
	}
	for _, text := range []string{"\x1b[31m👍", "\n", "\u202e👍", string([]byte{0xff}), strings.Repeat("👍", 65)} {
		if _, err := chat.ParseReaction("whatsapp:alice", text, time.UnixMilli(1000)); err == nil {
			t.Fatalf("unsafe reaction accepted: %q", text)
		}
	}
	if _, err := chat.ParseReaction("", "👍", time.UnixMilli(1000)); err == nil {
		t.Fatal("missing actor accepted")
	}
	if _, err := chat.ParseReaction("alice", "👍", time.UnixMilli(0)); err == nil {
		t.Fatal("invalid timestamp accepted")
	}
}
