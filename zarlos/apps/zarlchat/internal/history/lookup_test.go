package history_test

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
)

func TestAttachmentSurvivesCacheMissAndRevocationCannotReplay(t *testing.T) {
	db := open(t, ":memory:")
	defer db.Close()
	ctx := t.Context()
	store := history.New(db)
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	msg := chat.Message{ID: "photo", ChatID: "chat", Text: "caption", Kind: "image", Image: true, At: time.Now()}
	entry := history.Entry{Message: msg, Attachment: []byte("retained-media-key")}
	if err := store.Put(ctx, "a", entry); err != nil {
		t.Fatal(err)
	}
	// Replaying metadata with an evicted provider cache must not erase disk keys.
	if err := store.PutBatch(ctx, "a", []history.Entry{{Message: msg}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, "a", "chat", "photo")
	if err != nil || string(got.Attachment) != "retained-media-key" {
		t.Fatal("media key lost", err)
	}
	if err := store.Delete(ctx, "a", "chat", "photo"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, "a", "chat", "photo"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("revoked message retained", err)
	}
	if err := store.Put(ctx, "a", entry); err != nil {
		t.Fatal(err)
	}
	gotHistory, err := store.Load(ctx, "a", "chat")
	if err != nil || len(gotHistory) != 0 {
		t.Fatal("revoked history resurrected", err)
	}
	if err := store.Put(ctx, "b", entry); err != nil {
		t.Fatal(err)
	}
	gotHistory, err = store.Load(ctx, "b", "chat")
	if err != nil || len(gotHistory) != 1 {
		t.Fatal("revocation crossed accounts", err)
	}
}
