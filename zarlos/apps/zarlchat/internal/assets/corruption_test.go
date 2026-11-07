package assets_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func TestCorruptLocalAssetDoesNotBecomeReadyOrAdmitNetwork(t *testing.T) {
	db := database(t)
	f := &source{data: fixture(t)}
	s := store(t, db, f)
	ctx := t.Context()
	ref := chat.MediaRef{Kind: chat.Photo, ChatID: "chat", MessageID: "1"}
	if _, err := s.Get(ctx, "account", ref, chat.MediaQuery{}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := db.Exec(`UPDATE zarlchat_assets SET data=?,size=1 WHERE account=? AND key=?`, []byte("not the cached PNG"), "account", ref.Key()); err != nil {
		t.Fatal(err)
	}
	next := store(t, db, f)
	result, err := next.Get(ctx, "account", ref, chat.MediaQuery{Policy: chat.LocalOnly})
	if err != nil || result.HasAsset() || f.calls != 1 {
		t.Fatal("corrupt asset became ready or triggered remote work", err)
	}
}
