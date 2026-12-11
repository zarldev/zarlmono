package whatsapp_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

type reactionDecrypter struct {
	reply *waE2E.ReactionMessage
	err   error
}

func (d reactionDecrypter) DecryptReaction(context.Context, *events.Message) (*waE2E.ReactionMessage, error) {
	return d.reply, d.err
}

func canonicalReactionJID(jid types.JID) string { return "whatsapp:" + jid.ToNonAD().String() }

func plainReactionEvent() *events.Message {
	peer := types.NewJID("123", types.DefaultUserServer)
	return &events.Message{
		Info:    types.MessageInfo{MessageSource: types.MessageSource{Chat: peer, Sender: peer}, ID: "reaction-event-not-target", Timestamp: time.Unix(10, 0)},
		Message: &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: &waCommon.MessageKey{ID: proto.String("original"), RemoteJID: proto.String(peer.String()), FromMe: proto.Bool(true)}, Text: proto.String("👍🏽"), SenderTimestampMS: proto.Int64(12345)}},
	}
}

func TestReactionDecoderUsesTargetActorPerspectiveAndMilliseconds(t *testing.T) {
	self := types.NewJID("999", types.DefaultUserServer)
	decoder := whatsapp.NewReactionDecoder(self, types.EmptyJID, canonicalReactionJID, reactionDecrypter{})
	for _, text := range []string{"👍🏽", "❤️", ""} {
		event := plainReactionEvent()
		event.Message.ReactionMessage.Text = proto.String(text)
		got, recognized, err := decoder.Live(t.Context(), event)
		if err != nil || !recognized || got.MessageID != "original" || got.Reaction.SenderID != canonicalReactionJID(event.Info.Sender) || got.Reaction.Text != text || got.Reaction.At.UnixMilli() != 12345 {
			t.Fatalf("reaction actor/target/time: %+v %v %v", got, recognized, err)
		}
	}
	event := plainReactionEvent()
	event.Info.IsFromMe = true
	event.Info.Sender = types.NewJID("own-lid", types.HiddenUserServer)
	got, _, err := decoder.Live(t.Context(), event)
	if err != nil || got.Reaction.SenderID != canonicalReactionJID(self) {
		t.Fatalf("self reaction identity split: %+v %v", got, err)
	}
	event = plainReactionEvent()
	event.Info.Sender = types.NewJID("confirmed-lid", types.HiddenUserServer)
	event.Info.SenderAlt = types.NewJID("123", types.DefaultUserServer)
	event.Info.RecipientAlt = self // this is not the incoming actor
	event.Message.ReactionMessage.SenderTimestampMS = nil
	got, _, err = decoder.Live(t.Context(), event)
	if err != nil || got.Reaction.SenderID != "whatsapp:123@s.whatsapp.net" || !got.Reaction.At.Equal(event.Info.Timestamp) {
		t.Fatalf("alias/fallback time: %+v %v", got, err)
	}
}

func TestEncryptedReactionKeepsEnvelopeTargetWhenDecryptedKeyIsAbsent(t *testing.T) {
	event := plainReactionEvent()
	key := event.Message.GetReactionMessage().GetKey()
	event.Message = &waE2E.Message{EncReactionMessage: &waE2E.EncReactionMessage{TargetMessageKey: key}}
	decoder := whatsapp.NewReactionDecoder(types.NewJID("999", types.DefaultUserServer), types.EmptyJID, canonicalReactionJID, reactionDecrypter{reply: &waE2E.ReactionMessage{Text: proto.String("👩‍💻"), SenderTimestampMS: proto.Int64(15000)}})
	got, recognized, err := decoder.Live(t.Context(), event)
	if err != nil || !recognized || got.MessageID != "original" || got.Reaction.Text != "👩‍💻" {
		t.Fatalf("encrypted target lost: %+v %v %v", got, recognized, err)
	}
	decoder = whatsapp.NewReactionDecoder(types.NewJID("999", types.DefaultUserServer), types.EmptyJID, canonicalReactionJID, reactionDecrypter{err: errors.New("secret-canary")})
	_, recognized, err = decoder.Live(t.Context(), event)
	if !recognized || err == nil || strings.Contains(err.Error(), "secret-canary") {
		t.Fatal("decryption failure became a message or leaked provider diagnostics")
	}
}

func TestReactionDecoderRejectsMalformedInputWithoutCreatingRemoval(t *testing.T) {
	decoder := whatsapp.NewReactionDecoder(types.NewJID("999", types.DefaultUserServer), types.EmptyJID, canonicalReactionJID, reactionDecrypter{})
	for _, modify := range []struct {
		name  string
		apply func(*events.Message)
	}{
		{name: "missing-key", apply: func(e *events.Message) { e.Message.ReactionMessage.Key = nil }},
		{name: "missing-text", apply: func(e *events.Message) { e.Message.ReactionMessage.Text = nil }},
		{name: "cross-chat", apply: func(e *events.Message) { e.Message.ReactionMessage.Key.RemoteJID = proto.String("456@s.whatsapp.net") }},
		{name: "no-actor", apply: func(e *events.Message) { e.Info.Sender = types.EmptyJID }},
		{name: "unsafe-text", apply: func(e *events.Message) { e.Message.ReactionMessage.Text = proto.String("\x1b[31m") }},
		{name: "zero-explicit-time", apply: func(e *events.Message) { e.Message.ReactionMessage.SenderTimestampMS = proto.Int64(0) }},
	} {
		t.Run(modify.name, func(t *testing.T) {
			event := plainReactionEvent()
			modify.apply(event)
			_, recognized, err := decoder.Live(t.Context(), event)
			if !recognized || err == nil {
				t.Fatal("malformed reaction accepted or passed to normal ingestion")
			}
		})
	}
	event := plainReactionEvent()
	event.RawMessage = &waE2E.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{Message: event.Message}}
	event.Message = nil
	event.UnwrapRaw()
	if _, recognized, err := decoder.Live(t.Context(), event); err != nil || !recognized {
		t.Fatal("unwrapped companion reaction missed", err)
	}
	event.Message = &waE2E.Message{Conversation: proto.String("ordinary text")}
	if _, recognized, err := decoder.Live(t.Context(), event); err != nil || recognized {
		t.Fatal("ordinary text was intercepted", err)
	}
}

func TestHistoryReactionUsesParentTargetAndEmbeddedActor(t *testing.T) {
	self := types.NewJID("999", types.DefaultUserServer)
	decoder := whatsapp.NewReactionDecoder(self, types.EmptyJID, canonicalReactionJID, reactionDecrypter{})
	event := &events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: types.NewJID("456", types.GroupServer)}, ID: "parent-target", Timestamp: time.Unix(10, 0)},
		SourceWebMsg: &waWeb.WebMessageInfo{Reactions: []*waWeb.Reaction{
			{Key: &waCommon.MessageKey{ID: proto.String("reaction-one"), Participant: proto.String("123@s.whatsapp.net")}, Text: proto.String("👍"), SenderTimestampMS: proto.Int64(12000)},
			{Key: &waCommon.MessageKey{ID: proto.String("reaction-two"), FromMe: proto.Bool(true)}, Text: proto.String("❤️"), SenderTimestampMS: proto.Int64(13000)},
			{Key: &waCommon.MessageKey{Participant: proto.String("123@s.whatsapp.net")}, Text: proto.String(""), SenderTimestampMS: proto.Int64(14000)},
			{Key: &waCommon.MessageKey{}, Text: proto.String("invalid-group-actor"), SenderTimestampMS: proto.Int64(15000)},
		}},
	}
	got := decoder.History(t.Context(), event)
	if len(got) != 2 || got[0].SenderID != "whatsapp:123@s.whatsapp.net" || got[0].Text != "" || got[1].SenderID != canonicalReactionJID(self) || got[1].Text != "❤️" {
		t.Fatalf("embedded reaction actor/removal mishandled: %+v", got)
	}
}
