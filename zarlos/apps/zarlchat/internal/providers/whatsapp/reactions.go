package whatsapp

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

var errReactionDecryption = errors.New("reaction decryption unavailable")

// ReactionDecrypter decodes community reaction payloads using the original event
// and message-secret store. The encrypted envelope retains the target key.
type ReactionDecrypter interface {
	DecryptReaction(context.Context, *events.Message) (*waE2E.ReactionMessage, error)
}

// ReactionUpdate identifies a target independently of the reaction event's ID.
type ReactionUpdate struct {
	ChatID, MessageID string
	Reaction          chat.Reaction
}

// ReactionDecoder translates provider representations into validated actor states.
// canonical applies only provider-confirmed identity aliases, never display names.
type ReactionDecoder struct {
	self      types.JID
	selfLID   types.JID
	canonical func(types.JID) string
	decrypter ReactionDecrypter
}

// NewReactionDecoder assembles the account identity and provider capabilities.
// selfLID may be empty for accounts without one; it is never inferred from a peer.
func NewReactionDecoder(self, selfLID types.JID, canonical func(types.JID) string, decrypter ReactionDecrypter) ReactionDecoder {
	return ReactionDecoder{self: self, selfLID: selfLID, canonical: canonical, decrypter: decrypter}
}

func person(jid types.JID) bool {
	return jid.User != "" && (jid.Server == types.DefaultUserServer || jid.Server == types.HiddenUserServer)
}

func (d ReactionDecoder) actor(source types.MessageSource) (string, error) {
	jid := source.Sender
	if source.IsFromMe {
		jid = d.self
	} else if jid.Server == types.HiddenUserServer && source.SenderAlt.Server == types.DefaultUserServer {
		jid = source.SenderAlt
	}
	if !person(jid) {
		return "", errors.New("invalid reaction actor")
	}
	return d.canonical(jid.ToNonAD()), nil
}

func (d ReactionDecoder) target(info types.MessageInfo, key *waCommon.MessageKey) (string, string, error) {
	id := key.GetID()
	if id == "" || len(id) > 256 || !utf8.ValidString(id) || chat.Safe(id) != id || strings.Contains(id, "\n") || info.Chat.User == "" || (info.Chat.Server != types.DefaultUserServer && info.Chat.Server != types.HiddenUserServer && info.Chat.Server != types.GroupServer) {
		return "", "", errors.New("invalid reaction target")
	}
	chatID := d.canonical(info.Chat.ToNonAD())
	if remote := key.GetRemoteJID(); remote != "" {
		jid, err := types.ParseJID(remote)
		if err != nil || jid.User == "" || d.canonical(jid.ToNonAD()) != chatID {
			return "", "", errors.New("reaction target is outside its chat")
		}
	}
	return chatID, id, nil
}

// Live recognizes plain and encrypted reaction events before ordinary text
// ingestion. recognized remains true for invalid/decryption-failed reactions so
// they never become timeline messages. Target-key FromMe is not local ownership.
func (d ReactionDecoder) Live(ctx context.Context, event *events.Message) (ReactionUpdate, bool, error) {
	payload, key, recognized, err := d.reactionContent(ctx, event)
	if err != nil || !recognized {
		return ReactionUpdate{}, recognized, err
	}
	if payload == nil || payload.Text == nil {
		return ReactionUpdate{}, true, errors.New("missing reaction text")
	}
	chatID, id, err := d.target(event.Info, key)
	if err != nil {
		return ReactionUpdate{}, true, err
	}
	actor, err := d.actor(event.Info.MessageSource)
	if err != nil {
		return ReactionUpdate{}, true, err
	}
	at := event.Info.Timestamp
	if payload.SenderTimestampMS != nil {
		at = time.UnixMilli(payload.GetSenderTimestampMS())
	}
	reaction, err := chat.ParseReaction(actor, payload.GetText(), at)
	return ReactionUpdate{ChatID: chatID, MessageID: id, Reaction: reaction}, true, err
}

func (d ReactionDecoder) reactionContent(ctx context.Context, event *events.Message) (*waE2E.ReactionMessage, *waCommon.MessageKey, bool, error) {
	if encrypted := event.Message.GetEncReactionMessage(); encrypted != nil {
		key := encrypted.GetTargetMessageKey()
		if _, _, err := d.target(event.Info, key); err != nil {
			return nil, nil, true, err
		}
		payload, err := d.decrypter.DecryptReaction(ctx, event)
		if err != nil {
			return nil, nil, true, errReactionDecryption
		}
		return payload, key, true, nil // decrypted payload may have no Key
	}
	payload := event.Message.GetReactionMessage()
	if payload == nil {
		return nil, nil, false, nil
	}
	return payload, payload.GetKey(), true, nil
}

func (c *Client) reactionDecoder() ReactionDecoder {
	self := types.EmptyJID
	if c.client.Store.ID != nil {
		self = *c.client.Store.ID
	}
	return NewReactionDecoder(self, c.client.Store.LID, c.chatKey, c.client)
}

func (c *Client) applyReaction(update ReactionUpdate) {
	c.mu.Lock()
	account := c.account
	c.mu.Unlock()
	if account == "" {
		return
	}
	receiver := NewReactionReceiver(c.Book, c.archive, account)
	if err := receiver.Apply(c.ctx, update); err != nil {
		c.SetConnection("Reaction history unavailable · check profile storage", "", c.client.IsLoggedIn(), false)
	}
}

func (c *Client) publishMessage(event *events.Message, message chat.Message, name string, group, unread bool) {
	c.mu.Lock()
	account := c.account
	c.mu.Unlock()
	if account == "" {
		c.Put(message, name, group, unread)
		return
	}
	var embedded []chat.Reaction
	if !message.Redacted() {
		embedded = c.reactionDecoder().History(c.ctx, event)
	}
	receiver := NewReactionReceiver(c.Book, c.archive, account)
	if err := receiver.Publish(c.ctx, message, name, group, unread, embedded); err != nil {
		c.SetConnection("Reaction history unavailable · check profile storage", "", c.client.IsLoggedIn(), false)
	}
}
