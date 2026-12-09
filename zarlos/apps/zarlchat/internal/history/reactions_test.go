package history_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
)

func historyReaction(actor, text string, stamp int64) chat.Reaction {
	return chat.Reaction{SenderID: actor, Text: text, At: time.UnixMilli(stamp)}
}

func TestReactionHistoryPersistsBeforeTargetAndResistsSnapshotReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reactions.db")
	db := open(t, path)
	t.Cleanup(func() { _ = db.Close() })
	store := history.New(db)
	ctx := t.Context()
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	initial := historyReaction("alice", "👍", 1000)
	if _, err := store.ApplyReactions(ctx, "account", "chat", "target", []chat.Reaction{initial}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path)
	store = history.New(db)
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.Reactions(ctx, "account", "chat", "target"); err != nil || !slices.Equal(pending, []chat.Reaction{initial}) {
		t.Fatalf("pending state did not survive restart: %+v %v", pending, err)
	}
	message := chat.Message{ID: "target", ChatID: "chat", Text: "target arrived later", At: time.Unix(100, 0), Image: true}
	if err := store.Put(ctx, "account", history.Entry{Message: message, Attachment: []byte("attachment-ref")}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, "account", "chat", "target"); err != nil || !slices.Equal(got.Message.Reactions, []chat.Reaction{initial}) {
		t.Fatalf("pending reaction did not attach after restart: %+v %v", got, err)
	}
	removed := historyReaction("alice", "", 2000)
	if _, err := store.ApplyReactions(ctx, "account", "chat", "target", []chat.Reaction{removed}); err != nil {
		t.Fatal(err)
	}
	message.Reactions = []chat.Reaction{initial} // stale embedded history snapshot
	if err := store.Put(ctx, "account", history.Entry{Message: message}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(ctx, "account", "chat")
	if err != nil || len(got) != 1 || !slices.Equal(got[0].Message.Reactions, []chat.Reaction{removed}) || string(got[0].Attachment) != "attachment-ref" {
		t.Fatalf("target replay regressed removal or attachment: %+v %v", got, err)
	}
	other, err := store.Reactions(ctx, "other-account", "chat", "target")
	if err != nil || len(other) != 0 {
		t.Fatal("reactions crossed account boundary", err)
	}
	other, err = store.Reactions(ctx, "account", "other-chat", "target")
	if err != nil || len(other) != 0 {
		t.Fatal("reactions crossed chat boundary", err)
	}
}

func TestReactionHistoryClearsPrivateAndRevokedTargetsAndRejectsReplays(t *testing.T) {
	db := open(t, ":memory:")
	t.Cleanup(func() { _ = db.Close() })
	store := history.New(db)
	ctx := t.Context()
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"private", "revoked"} {
		update := []chat.Reaction{historyReaction("alice", "👍", 1000)}
		if _, err := store.ApplyReactions(ctx, "account", "chat", kind, update); err != nil {
			t.Fatal(err)
		}
		if kind == "private" {
			if err := store.Put(ctx, "account", history.Entry{Message: chat.Message{ID: kind, ChatID: "chat", Kind: "private", Reactions: update}}); err != nil {
				t.Fatal(err)
			}
		} else if err := store.Delete(ctx, "account", "chat", kind); err != nil {
			t.Fatal(err)
		}
		if got, err := store.ApplyReactions(ctx, "account", "chat", kind, []chat.Reaction{historyReaction("alice", "❤️", 3000)}); err != nil || len(got) != 0 {
			t.Fatalf("%s reaction resurrected: %+v %v", kind, got, err)
		}
	}
}

func TestReactionHistoryValidatesStoredRowsAndLoadsLegacyBodies(t *testing.T) {
	db := open(t, ":memory:")
	t.Cleanup(func() { _ = db.Close() })
	store := history.New(db)
	ctx := t.Context()
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	legacy := `{"Message":{"ID":"legacy","ChatID":"chat","Text":"old saved message"}}`
	if _, err := db.ExecContext(ctx, `INSERT INTO zarlchat_messages(account,chat_id,id,timestamp,body) VALUES('account','chat','legacy',0,?)`, legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO zarlchat_reactions(account,chat_id,message_id,sender_id,text,at) VALUES('account','chat','legacy','bad',?,1000)`, "\x1b[31m"); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, "account", "chat", "legacy")
	if err != nil || got.Message.Text != "old saved message" || len(got.Message.Reactions) != 0 {
		t.Fatalf("legacy/corrupt state mishandled: %+v %v", got, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.ApplyReactions(cancelled, "account", "chat", "target", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled reaction update = %v", err)
	}
}

func TestReactionHistoryBoundsActorsAndMatchesMemoryTieOrdering(t *testing.T) {
	db := open(t, ":memory:")
	t.Cleanup(func() { _ = db.Close() })
	store := history.New(db)
	ctx := t.Context()
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	var updates []chat.Reaction
	for i := range chat.MaxReactions {
		updates = append(updates, historyReaction(fmt.Sprintf("%03d", i), "👍", int64(i+1)))
	}
	if _, err := store.ApplyReactions(ctx, "account", "chat", "target", updates); err != nil {
		t.Fatal(err)
	}
	next := []chat.Reaction{historyReaction("new", "❤️", 1000), historyReaction("new", "😂", 1000), historyReaction("new", "", 1000), historyReaction("new", "❤️", 1000)}
	for _, update := range next {
		if _, err := store.ApplyReactions(ctx, "account", "chat", "target", []chat.Reaction{update}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Reactions(ctx, "account", "chat", "target")
	want := chat.MergeReactions(updates, next)
	if err != nil || !slices.Equal(got, want) || len(got) != chat.MaxReactions {
		t.Fatalf("storage/memory bounds or ordering differ: %+v %v", got, err)
	}
}

func TestReactionHistoryBoundsPendingRecordsPerAccount(t *testing.T) {
	db := open(t, ":memory:")
	t.Cleanup(func() { _ = db.Close() })
	store := history.New(db)
	ctx := t.Context()
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	// Seed a full pending-state budget as a storage fixture, then exercise the
	// public writer that must prune it without affecting another account.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	for i := range 16384 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO zarlchat_reactions(account,chat_id,message_id,sender_id,text,at) VALUES('account','chat',?,'actor','👍',?)`, fmt.Sprintf("pending-%05d", i), i+1); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyReactions(ctx, "other", "chat", "pending-00000", []chat.Reaction{historyReaction("actor", "❤️", 1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyReactions(ctx, "account", "chat", "newest", []chat.Reaction{historyReaction("actor", "👍", 20000)}); err != nil {
		t.Fatal(err)
	}
	oldest, err := store.Reactions(ctx, "account", "chat", "pending-00000")
	if err != nil || len(oldest) != 0 {
		t.Fatal("oldest pending state exceeded account budget", err)
	}
	other, err := store.Reactions(ctx, "other", "chat", "pending-00000")
	if err != nil || len(other) != 1 {
		t.Fatal("pruning crossed account boundary", err)
	}
}
