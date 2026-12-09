package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

// ErrNoHistoryAnchor means no retained ordinary message can anchor a phone request.
var ErrNoHistoryAnchor = errors.New("no retained message can anchor history refresh")

// HistoryRequester supplies the pinned peer-history protocol, not user chat sends.
type HistoryRequester interface {
	BuildHistorySyncRequest(*types.MessageInfo, int) *waE2E.Message
	SendPeerMessage(context.Context, *waE2E.Message) (whatsmeow.SendResponse, error)
}

// RequestHistory asks the primary phone for up to fifty messages preceding the
// real retained anchor. The anchor itself is excluded; neither message nor
// reaction completeness is guaranteed by the provider. No IDs/times are invented.
func RequestHistory(ctx context.Context, requester HistoryRequester, anchor chat.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasPrefix(anchor.ChatID, "whatsapp:") || anchor.ID == "" || anchor.At.Unix() <= 0 || anchor.Redacted() {
		return ErrNoHistoryAnchor
	}
	jid, err := types.ParseJID(strings.TrimPrefix(anchor.ChatID, "whatsapp:"))
	if err != nil || jid.User == "" || (jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer && jid.Server != types.GroupServer) {
		return ErrNoHistoryAnchor
	}
	info := types.MessageInfo{MessageSource: types.MessageSource{Chat: jid, IsFromMe: anchor.Mine, IsGroup: jid.Server == types.GroupServer}, ID: anchor.ID, Timestamp: anchor.At}
	request := requester.BuildHistorySyncRequest(&info, 50)
	if _, err := requester.SendPeerMessage(ctx, request); err != nil {
		return fmt.Errorf("request phone history: %w", err)
	}
	return nil
}

// RefreshHistory requests a bounded overlap of cached history from the linked
// phone, allowing supplied reaction snapshots to be ingested on existing targets.
// It cannot pair, open profiles, or replay user messages. Close cancels and joins it.
func (c *Client) RefreshHistory(ctx context.Context, chatID string) error {
	if !c.begin() {
		return context.Canceled
	}
	defer c.wg.Done()
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client == nil || !client.IsConnected() || !client.IsLoggedIn() {
		return errors.New("history refresh needs a linked connection")
	}
	for _, conversation := range c.Book.Snapshot().Chats {
		if conversation.ID == chatID && conversation.Private {
			return errors.New("privacy-mode history stays on the phone")
		}
	}
	messages := c.Book.Messages(chatID)
	var anchor chat.Message
	for i := len(messages) - 1; i >= 0; i-- {
		candidate := messages[i]
		if !candidate.Redacted() && candidate.At.Unix() > 0 && candidate.ID != "" {
			anchor = candidate
			break
		}
	}
	if anchor.ID == "" {
		return ErrNoHistoryAnchor
	}
	op, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	stopParent := context.AfterFunc(ctx, cancel)
	defer stopParent()
	return RequestHistory(op, client, anchor)
}
