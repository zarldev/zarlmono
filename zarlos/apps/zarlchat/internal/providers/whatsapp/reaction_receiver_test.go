package whatsapp_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

var _ whatsapp.ReactionArchive = (*history.Store)(nil)

func reactionStore(t *testing.T) *history.Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	store := history.New(db)
	if err := store.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	return store
}

type handoffArchive struct {
	*history.Store
	captured chan struct{}
	release  chan struct{}
}

func (s handoffArchive) Reactions(ctx context.Context, account, chatID, id string) ([]chat.Reaction, error) {
	snapshot, err := s.Store.Reactions(ctx, account, chatID, id)
	close(s.captured)
	select {
	case <-s.release:
		return snapshot, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestReactionPublicationClosesConcurrentHistoryLiveHandoffGap(t *testing.T) {
	store := reactionStore(t)
	book := chat.NewBook()
	archive := handoffArchive{Store: store, captured: make(chan struct{}), release: make(chan struct{})}
	receiver := whatsapp.NewReactionReceiver(book, archive, "account")
	ctx, cancel := context.WithCancel(t.Context())
	finished := make(chan struct{})
	result := make(chan error, 1)
	t.Cleanup(func() { cancel(); <-finished })
	go func() {
		result <- receiver.Publish(ctx, chat.Message{ID: "target", ChatID: "chat", Text: "history target"}, "Alice", false, false, nil)
		close(finished)
	}()
	<-archive.captured // durable read captured an empty, potentially stale snapshot
	if len(book.Messages("chat")) != 1 {
		t.Fatal("target was not published before its final durable read")
	}
	update := whatsapp.ReactionUpdate{ChatID: "chat", MessageID: "target", Reaction: chat.Reaction{SenderID: "actor", Text: "👍", At: time.UnixMilli(1000)}}
	if err := receiver.Apply(t.Context(), update); err != nil {
		t.Fatal(err)
	}
	close(archive.release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	got := book.Messages("chat")[0].Reactions
	if len(got) != 1 || got[0].Text != "👍" {
		t.Fatalf("stale publication read lost live reaction: %+v", got)
	}
}

func TestReactionReceiverReconcilesPendingUpdatesWithoutInventingMessages(t *testing.T) {
	store := reactionStore(t)
	book := chat.NewBook()
	receiver := whatsapp.NewReactionReceiver(book, store, "account")
	update := whatsapp.ReactionUpdate{ChatID: "chat", MessageID: "target", Reaction: chat.Reaction{SenderID: "actor", Text: "❤️", At: time.UnixMilli(1000)}}
	if err := receiver.Apply(t.Context(), update); err != nil {
		t.Fatal(err)
	}
	if len(book.Messages("chat")) != 0 || len(book.Snapshot().Chats) != 0 {
		t.Fatal("pending reaction created timeline/conversation activity")
	}
	if err := receiver.Publish(t.Context(), chat.Message{ID: "target", ChatID: "chat", Text: "arrived later"}, "Alice", false, false, nil); err != nil {
		t.Fatal(err)
	}
	got := book.Messages("chat")[0].Reactions
	if len(got) != 1 || got[0].Text != "❤️" || book.Snapshot().Chats[0].Unread != 0 {
		t.Fatalf("pending reaction handoff failed: %+v", got)
	}
}
