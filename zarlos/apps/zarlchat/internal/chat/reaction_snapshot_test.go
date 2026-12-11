package chat_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func TestHistoricalReactionWithoutTimeDisplaysButCannotOverrideKnownRemoval(t *testing.T) {
	snapshot, err := chat.ParseHistoricalReaction("actor", "👍", time.Time{})
	if err != nil || !snapshot.At.IsZero() || snapshot.Text != "👍" {
		t.Fatal("unversioned historical snapshot rejected or given an invented time", err)
	}
	if _, err := chat.ParseReaction("actor", "👍", time.Time{}); err == nil {
		t.Fatal("live parsing accepted missing timestamp")
	}
	removed := chat.Reaction{SenderID: "actor", Text: "", At: time.UnixMilli(5000)}
	for _, merged := range [][]chat.Reaction{chat.MergeReactions([]chat.Reaction{snapshot}, []chat.Reaction{removed}), chat.MergeReactions([]chat.Reaction{removed}, []chat.Reaction{snapshot})} {
		if len(merged) != 1 || merged[0] != removed {
			t.Fatalf("unknown-time snapshot resurrected known removal: %+v", merged)
		}
	}
	if _, err := chat.ParseHistoricalReaction("actor", "\x1b[31m", time.Time{}); err == nil {
		t.Fatal("historical parsing bypassed text validation")
	}
	if _, err := chat.ParseHistoricalReaction("actor", "👍", time.UnixMilli(-1)); err == nil {
		t.Fatal("negative explicit history timestamp accepted")
	}
}
