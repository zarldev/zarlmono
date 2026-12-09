package whatsapp_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/history"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

func reactionHistoryParent() *events.Message {
	return &events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: types.NewJID("456", types.GroupServer), Sender: types.NewJID("777", types.DefaultUserServer)}, ID: "original", Timestamp: time.Unix(999999, 0)}, SourceWebMsg: &waWeb.WebMessageInfo{}}
}

func reactionAddOn(text string) *waWeb.MessageAddOn {
	return &waWeb.MessageAddOn{
		MessageAddOnType: waWeb.MessageAddOn_REACTION.Enum(),
		MessageAddOnKey:  &waCommon.MessageKey{ID: proto.String("real-reaction-event"), Participant: proto.String("123@s.whatsapp.net"), RemoteJID: proto.String("456@g.us")},
		MessageAddOn:     &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: &waCommon.MessageKey{ID: proto.String("original"), RemoteJID: proto.String("456@g.us"), FromMe: proto.Bool(true)}, Text: proto.String(text)}},
	}
}

func TestHistoricalReactionTimestampPolicyAndActorTargetSeparation(t *testing.T) {
	decoder := whatsapp.NewReactionDecoder(types.NewJID("999", types.DefaultUserServer), types.EmptyJID, canonicalReactionJID, reactionDecrypter{})
	for _, test := range []struct {
		name                  string
		nested, outer, server int64
		want                  int64
	}{
		{name: "nested-sender", nested: 5000, outer: 6000, server: 9000, want: 5000},
		{name: "outer-sender", outer: 6000, server: 9000, want: 6000},
		{name: "server-only-unversioned", server: 999999999},
		{name: "no-time-unversioned"},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := reactionHistoryParent()
			addon := reactionAddOn("👍")
			addon.MessageAddOn.ReactionMessage.SenderTimestampMS = proto.Int64(test.nested)
			addon.SenderTimestampMS, addon.ServerTimestampMS = proto.Int64(test.outer), proto.Int64(test.server)
			event.SourceWebMsg.MessageAddOns = []*waWeb.MessageAddOn{addon}
			got := decoder.History(t.Context(), event)
			if len(got) != 1 || got[0].SenderID != "whatsapp:123@s.whatsapp.net" || got[0].Text != "👍" {
				t.Fatalf("add-on actor/target decoding failed: %+v", got)
			}
			if test.want == 0 && !got[0].At.IsZero() || test.want != 0 && got[0].At.UnixMilli() != test.want {
				t.Fatalf("invented/mixed timestamp: %+v", got[0])
			}
		})
	}
}

func TestHistoryMergesFlattenedAndAddOnSnapshotsAndPreservesUnknownTime(t *testing.T) {
	self := types.NewJID("999", types.DefaultUserServer)
	decoder := whatsapp.NewReactionDecoder(self, types.EmptyJID, canonicalReactionJID, reactionDecrypter{})
	event := reactionHistoryParent()
	event.SourceWebMsg.Reactions = []*waWeb.Reaction{{Key: &waCommon.MessageKey{Participant: proto.String("123@s.whatsapp.net")}, Text: proto.String("👍")}, {Key: &waCommon.MessageKey{FromMe: proto.Bool(true)}, Text: proto.String("❤️")}}
	addon := reactionAddOn("")
	addon.SenderTimestampMS = proto.Int64(20000)
	event.SourceWebMsg.MessageAddOns = []*waWeb.MessageAddOn{addon}
	got := decoder.History(t.Context(), event)
	if len(got) != 2 || got[0].Text != "" || got[0].At.UnixMilli() != 20000 || got[1].SenderID != canonicalReactionJID(self) || !got[1].At.IsZero() {
		t.Fatalf("overlapping snapshots/removal/self state regressed: %+v", got)
	}
}

type historyReactionDecrypter struct {
	event *events.Message
	err   error
}

func (d *historyReactionDecrypter) DecryptReaction(_ context.Context, event *events.Message) (*waE2E.ReactionMessage, error) {
	d.event = event
	return &waE2E.ReactionMessage{Text: proto.String("👩‍💻"), SenderTimestampMS: proto.Int64(25000)}, d.err
}

func TestEncryptedHistoryAddOnUsesActorEventAndEnvelopeTarget(t *testing.T) {
	decrypter := &historyReactionDecrypter{}
	decoder := whatsapp.NewReactionDecoder(types.NewJID("999", types.DefaultUserServer), types.EmptyJID, canonicalReactionJID, decrypter)
	event := reactionHistoryParent()
	addon := reactionAddOn("unused")
	addon.MessageAddOn = &waE2E.Message{EncReactionMessage: &waE2E.EncReactionMessage{TargetMessageKey: &waCommon.MessageKey{ID: proto.String("original"), RemoteJID: proto.String("456@g.us")}}}
	event.SourceWebMsg.MessageAddOns = []*waWeb.MessageAddOn{addon}
	got := decoder.History(t.Context(), event)
	if len(got) != 1 || got[0].Text != "👩‍💻" || decrypter.event.Info.Sender.String() != "123@s.whatsapp.net" || decrypter.event.Info.ID != "real-reaction-event" {
		t.Fatalf("encrypted history used parent as reaction actor: %+v", got)
	}
	decrypter.err = errors.New("secret-canary")
	if got := decoder.History(t.Context(), event); len(got) != 0 {
		t.Fatal("failed encrypted history became a displayed reaction")
	}
}

func TestHistoricalReactionRejectsMalformedAndPrivateMetadata(t *testing.T) {
	decoder := whatsapp.NewReactionDecoder(types.NewJID("999", types.DefaultUserServer), types.EmptyJID, canonicalReactionJID, reactionDecrypter{})
	for _, test := range []struct {
		name   string
		modify func(*waWeb.MessageAddOn)
	}{
		{name: "other-type", modify: func(a *waWeb.MessageAddOn) { a.MessageAddOnType = waWeb.MessageAddOn_POLL_UPDATE.Enum() }},
		{name: "missing-actor", modify: func(a *waWeb.MessageAddOn) { a.MessageAddOnKey = nil }},
		{name: "missing-group-participant", modify: func(a *waWeb.MessageAddOn) { a.MessageAddOnKey.Participant = nil }},
		{name: "other-target", modify: func(a *waWeb.MessageAddOn) { a.MessageAddOn.ReactionMessage.Key.ID = proto.String("other") }},
		{name: "other-chat", modify: func(a *waWeb.MessageAddOn) { a.MessageAddOn.ReactionMessage.Key.RemoteJID = proto.String("789@g.us") }},
		{name: "missing-text", modify: func(a *waWeb.MessageAddOn) { a.MessageAddOn.ReactionMessage.Text = nil }},
		{name: "negative-time", modify: func(a *waWeb.MessageAddOn) { a.MessageAddOn.ReactionMessage.SenderTimestampMS = proto.Int64(-1) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			event := reactionHistoryParent()
			addon := reactionAddOn("👍")
			test.modify(addon)
			event.SourceWebMsg.MessageAddOns = []*waWeb.MessageAddOn{addon}
			if got := decoder.History(t.Context(), event); len(got) != 0 {
				t.Fatalf("invalid metadata accepted: %+v", got)
			}
		})
	}
	event := reactionHistoryParent()
	event.SourceWebMsg.MessageAddOns = []*waWeb.MessageAddOn{reactionAddOn("👍")}
	event.SourceWebMsg.EphemeralDuration = proto.Uint32(86400)
	if got := decoder.History(t.Context(), event); len(got) != 0 {
		t.Fatal("private historical metadata was retained")
	}
}

func TestMetadataOnlyReactionHistoryUpdatesCachedTargetWithoutActivity(t *testing.T) {
	store := reactionStore(t)
	book := chat.NewBook()
	event := reactionHistoryParent() // deliberately no message body
	message := chat.Message{ID: event.Info.ID, ChatID: canonicalReactionJID(event.Info.Chat), Text: "cached body", At: time.Unix(100, 0)}
	if err := store.Put(t.Context(), "account", history.Entry{Message: message}); err != nil {
		t.Fatal(err)
	}
	book.Put(message, "Group", true, true)
	before := book.Snapshot().Chats[0]
	event.SourceWebMsg.MessageAddOns = []*waWeb.MessageAddOn{reactionAddOn("👍")}
	decoder := whatsapp.NewReactionDecoder(types.NewJID("999", types.DefaultUserServer), types.EmptyJID, canonicalReactionJID, reactionDecrypter{})
	receiver := whatsapp.NewReactionReceiver(book, store, "account")
	if err := receiver.Restore(t.Context(), message.ChatID, message.ID, decoder.History(t.Context(), event)); err != nil {
		t.Fatal(err)
	}
	got := book.Messages(message.ChatID)
	if len(got) != 1 || got[0].Text != message.Text || len(got[0].Reactions) != 1 || !got[0].Reactions[0].At.IsZero() || book.Snapshot().Chats[0] != before {
		t.Fatalf("metadata restoration changed message/activity or lost reaction: %+v", got)
	}
}
