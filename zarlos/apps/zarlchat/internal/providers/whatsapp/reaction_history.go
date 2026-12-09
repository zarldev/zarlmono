package whatsapp

import (
	"context"
	"errors"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

// History translates flattened snapshots and typed reaction add-ons retained by
// ParseWebMessage. Missing sender times produce unversioned snapshots, never a
// fabricated current/parent time. Versioned live changes always take precedence.
func (d ReactionDecoder) History(ctx context.Context, event *events.Message) []chat.Reaction {
	if ctx.Err() != nil || privateReactionHistory(event) {
		return nil
	}
	var reactions []chat.Reaction
	for i, entry := range event.SourceWebMsg.GetReactions() {
		if i >= 512 || ctx.Err() != nil {
			break
		}
		if entry == nil || entry.Text == nil {
			continue
		}
		source, ok := d.historyActor(event.Info, entry.GetKey())
		if !ok {
			continue
		}
		actor, err := d.actor(source)
		if err != nil {
			continue
		}
		if reaction, err := historicalReaction(actor, entry.GetText(), entry.GetSenderTimestampMS()); err == nil {
			reactions = append(reactions, reaction)
		}
	}
	for i, addon := range event.SourceWebMsg.GetMessageAddOns() {
		if i >= 512 || ctx.Err() != nil {
			break
		}
		if reaction, ok := d.historyAddOn(ctx, event, addon); ok {
			reactions = append(reactions, reaction)
		}
	}
	return chat.MergeReactions(nil, reactions)
}

func privateReactionHistory(event *events.Message) bool {
	return event.IsEphemeral || event.IsViewOnce || event.IsViewOnceV2 || event.IsViewOnceV2Extension || event.SourceWebMsg.GetEphemeralDuration() > 0
}

func historicalReaction(actor, text string, stamp int64) (chat.Reaction, error) {
	at := time.Time{}
	if stamp != 0 {
		at = time.UnixMilli(stamp)
	}
	return chat.ParseHistoricalReaction(actor, text, at)
}

func (d ReactionDecoder) historyActor(info types.MessageInfo, key *waCommon.MessageKey) (types.MessageSource, bool) {
	if key == nil {
		return types.MessageSource{}, false
	}
	remote := key.GetRemoteJID()
	if _, _, err := d.target(info, &waCommon.MessageKey{ID: &info.ID, RemoteJID: &remote}); err != nil {
		return types.MessageSource{}, false
	}
	source := types.MessageSource{Chat: info.Chat, IsFromMe: key.GetFromMe(), IsGroup: info.Chat.Server == types.GroupServer, AddressingMode: info.AddressingMode}
	switch {
	case key.GetParticipant() != "":
		var err error
		source.Sender, err = types.ParseJID(key.GetParticipant())
		if err != nil {
			return types.MessageSource{}, false
		}
	case source.IsFromMe:
		source.Sender = d.self
		if info.AddressingMode == types.AddressingModeLID || info.Chat.Server == types.HiddenUserServer {
			source.Sender = d.selfLID
		}
	case !source.IsGroup:
		source.Sender = info.Chat
	}
	source.Sender = source.Sender.ToNonAD()
	if !person(source.Sender) || source.IsFromMe && source.Sender != d.self.ToNonAD() && source.Sender != d.selfLID.ToNonAD() {
		return types.MessageSource{}, false
	}
	return source, true
}

func (d ReactionDecoder) historyAddOn(ctx context.Context, parent *events.Message, addon *waWeb.MessageAddOn) (chat.Reaction, bool) {
	if addon.GetMessageAddOnType() != waWeb.MessageAddOn_REACTION {
		return chat.Reaction{}, false
	}
	source, ok := d.historyActor(parent.Info, addon.GetMessageAddOnKey())
	if !ok {
		return chat.Reaction{}, false
	}
	event := &events.Message{Info: parent.Info, RawMessage: addon.GetMessageAddOn()}
	event.Info.MessageSource = source
	event.Info.ID = addon.GetMessageAddOnKey().GetID()
	event.UnwrapRaw()
	if privateReactionHistory(event) {
		return chat.Reaction{}, false
	}
	if encrypted := event.Message.GetEncReactionMessage(); encrypted != nil && encrypted.GetTargetMessageKey().GetID() != parent.Info.ID {
		return chat.Reaction{}, false
	}
	payload, key, recognized, err := d.historyContent(ctx, event, addon.GetMessageAddOnKey())
	if err != nil || !recognized || payload == nil || payload.Text == nil {
		return chat.Reaction{}, false
	}
	// A snapshot's containing message is authoritative for its target. A
	// supplied nested reference must agree; it is never the actor identity.
	if target := key.GetID(); target != "" && target != parent.Info.ID {
		return chat.Reaction{}, false
	}
	remote := key.GetRemoteJID()
	if _, _, err := d.target(parent.Info, &waCommon.MessageKey{ID: &parent.Info.ID, RemoteJID: &remote}); err != nil {
		return chat.Reaction{}, false
	}
	actor, err := d.actor(source)
	if err != nil {
		return chat.Reaction{}, false
	}
	stamp := payload.GetSenderTimestampMS()
	if stamp == 0 {
		stamp = addon.GetSenderTimestampMS()
	}
	// ServerTimestampMS is not a sender-clock version. Server-only snapshots
	// remain unversioned, so they cannot overwrite timestamped live removals.
	reaction, err := historicalReaction(actor, payload.GetText(), stamp)
	return reaction, err == nil
}

// Old own-reaction snapshots may omit the sender namespace. Try only the two
// actual account identities, never a peer-derived alias or invented sender.
func (d ReactionDecoder) historyContent(ctx context.Context, event *events.Message, actorKey *waCommon.MessageKey) (*waE2E.ReactionMessage, *waCommon.MessageKey, bool, error) {
	payload, key, recognized, err := d.reactionContent(ctx, event)
	if !errors.Is(err, errReactionDecryption) || !event.Info.IsFromMe || actorKey.GetParticipant() != "" || ctx.Err() != nil {
		return payload, key, recognized, err
	}
	alternate := d.selfLID.ToNonAD()
	if alternate == event.Info.Sender {
		alternate = d.self.ToNonAD()
	}
	if !person(alternate) || alternate == event.Info.Sender {
		return payload, key, recognized, err
	}
	event.Info.Sender = alternate
	return d.reactionContent(ctx, event)
}

func (c *Client) applyHistoryMetadata(event *events.Message) {
	embedded := c.reactionDecoder().History(c.ctx, event)
	if len(embedded) == 0 {
		return
	}
	c.mu.Lock()
	account := c.account
	c.mu.Unlock()
	if account == "" {
		return
	}
	receiver := NewReactionReceiver(c.Book, c.archive, account)
	if err := receiver.Restore(c.ctx, c.chatKey(event.Info.Chat), event.Info.ID, embedded); err != nil {
		c.SetConnection("Reaction history unavailable · check profile storage", "", c.client.IsLoggedIn(), false)
	}
}
