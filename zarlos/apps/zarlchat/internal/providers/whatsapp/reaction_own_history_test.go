package whatsapp_test

import (
	"context"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

type ownHistoryDecrypter struct {
	expected types.JID
	senders  []types.JID
}

func (d *ownHistoryDecrypter) DecryptReaction(_ context.Context, event *events.Message) (*waE2E.ReactionMessage, error) {
	d.senders = append(d.senders, event.Info.Sender)
	if event.Info.Sender != d.expected || !event.Info.IsFromMe {
		return nil, errors.New("cryptographic actor mismatch")
	}
	return &waE2E.ReactionMessage{Text: proto.String("👍"), SenderTimestampMS: proto.Int64(25000)}, nil
}

func TestOwnEncryptedHistoricalReactionUsesActualAccountSenderBeforeDecryption(t *testing.T) {
	self, selfLID := types.NewJID("999", types.DefaultUserServer), types.NewJID("own-lid", types.HiddenUserServer)
	for _, test := range []struct {
		name        string
		mode        types.AddressingMode
		participant string
		expected    types.JID
		attempts    int
	}{
		{name: "own-group-no-participant", expected: self, attempts: 1},
		{name: "own-lid-mode", mode: types.AddressingModeLID, expected: selfLID, attempts: 1},
		{name: "explicit-own-lid", participant: selfLID.String(), expected: selfLID, attempts: 1},
		{name: "ambiguous-old-namespace", expected: selfLID, attempts: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			decrypter := &ownHistoryDecrypter{expected: test.expected}
			decoder := whatsapp.NewReactionDecoder(self, selfLID, canonicalReactionJID, decrypter)
			event := reactionHistoryParent()
			event.Info.AddressingMode = test.mode
			addon := reactionAddOn("unused")
			addon.MessageAddOnKey = &waCommon.MessageKey{ID: proto.String("own-reaction"), FromMe: proto.Bool(true)}
			if test.participant != "" {
				addon.MessageAddOnKey.Participant = proto.String(test.participant)
			}
			addon.MessageAddOn = &waE2E.Message{EncReactionMessage: &waE2E.EncReactionMessage{TargetMessageKey: &waCommon.MessageKey{ID: proto.String("original"), RemoteJID: proto.String("456@g.us")}}}
			event.SourceWebMsg.MessageAddOns = []*waWeb.MessageAddOn{addon}
			got := decoder.History(t.Context(), event)
			if len(got) != 1 || got[0].SenderID != canonicalReactionJID(self) || got[0].Text != "👍" || len(decrypter.senders) != test.attempts {
				t.Fatalf("own actor/decryption state incorrect: reactions=%+v senders=%+v", got, decrypter.senders)
			}
			for _, sender := range decrypter.senders {
				if sender != self && sender != selfLID {
					t.Fatalf("invented or peer crypto actor: %v", sender)
				}
			}
		})
	}
}
