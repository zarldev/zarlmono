package history_test

import (
	"database/sql"
	"fmt"
	"image"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
)

func open(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}
func TestHistorySurvivesRestartAndKeepsAccountIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	ctx := t.Context()
	db := open(t, path)
	store := history.New(db)
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	thumb := chat.Thumbnail(image.NewRGBA(image.Rect(0, 0, 160, 90)))
	msg := chat.Message{ID: "one", ChatID: "whatsapp:chat", Sender: "Alice", SenderID: "whatsapp:alice", Text: "A saved conversation", Image: true, Kind: "image", Thumbnail: thumb, At: time.Now()}
	if err := store.Put(ctx, "account-a", history.Entry{Message: msg, Attachment: []byte("sensitive-reference")}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path)
	defer db.Close()
	store = history.New(db)
	got, err := store.Load(ctx, "account-a", msg.ChatID)
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if got[0].Message.Text != msg.Text || got[0].Message.Thumbnail != thumb || string(got[0].Attachment) != "sensitive-reference" {
		t.Fatal("history did not round-trip")
	}
	other, err := store.Load(ctx, "account-b", msg.ChatID)
	if err != nil || len(other) != 0 {
		t.Fatal("account history crossed", err)
	}
	got[0].Message.Kind = "removed"
	got[0].Message.Text = "[Message removed]"
	if err := store.Put(ctx, "account-a", got[0]); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(ctx, "account-a", msg.ChatID)
	if err != nil || got[0].Message.Image || got[0].Message.Thumbnail != "" || len(got[0].Attachment) != 0 {
		t.Fatal("revoked media retained", err)
	}
}
func TestHistoryBoundAndDeduplication(t *testing.T) {
	db := open(t, ":memory:")
	defer db.Close()
	store := history.New(db)
	ctx := t.Context()
	if err := store.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 105 {
		m := chat.Message{ID: fmt.Sprintf("%03d", i), ChatID: "chat", Text: "text", At: now.Add(time.Duration(i) * time.Second)}
		if err := store.Put(ctx, "account", history.Entry{Message: m}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Load(ctx, "account", "chat")
	if err != nil || len(got) != 100 || got[0].Message.ID != "005" {
		t.Fatal("unbounded history", len(got), err)
	}
	got[99].Message.Text = "edited"
	if err := store.Put(ctx, "account", got[99]); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(ctx, "account", "chat")
	if err != nil || len(got) != 100 || got[99].Message.Text != "edited" {
		t.Fatal("duplicate message", err)
	}
}
