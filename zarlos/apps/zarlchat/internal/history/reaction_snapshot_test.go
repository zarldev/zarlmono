package history_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
)

func TestUnversionedReactionSnapshotsSurviveRestartWithoutResurrectingRemovals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snapshots.db")
	db := open(t, path)
	t.Cleanup(func() { _ = db.Close() })
	store := history.New(db)
	ctx := t.Context()
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, err := chat.ParseHistoricalReaction("actor", "👍", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	message := chat.Message{ID: "target", ChatID: "chat", Text: "cached target", Reactions: []chat.Reaction{snapshot}}
	if err := store.Put(ctx, "account", history.Entry{Message: message}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path)
	store = history.New(db)
	got, err := store.Get(ctx, "account", "chat", "target")
	if err != nil || len(got.Message.Reactions) != 1 || !got.Message.Reactions[0].At.IsZero() || got.Message.Reactions[0].Text != "👍" {
		t.Fatalf("unversioned state was lost or assigned a new time: %+v %v", got, err)
	}
	removed := chat.Reaction{SenderID: "actor", Text: "", At: time.UnixMilli(5000)}
	if _, err := store.ApplyReactions(ctx, "account", "chat", "target", []chat.Reaction{removed}); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "account", history.Entry{Message: message}); err != nil {
		t.Fatal(err)
	}
	got, err = store.Get(ctx, "account", "chat", "target")
	if err != nil || len(got.Message.Reactions) != 1 || got.Message.Reactions[0] != removed {
		t.Fatalf("old snapshot resurrected a known removal after replay: %+v %v", got, err)
	}
}
