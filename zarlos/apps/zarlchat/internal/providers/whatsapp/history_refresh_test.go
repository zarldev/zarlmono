package whatsapp_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

type historyRequester struct {
	request *waE2E.Message
	err     error
}

func (*historyRequester) BuildHistorySyncRequest(info *types.MessageInfo, count int) *waE2E.Message {
	return new(whatsmeow.Client).BuildHistorySyncRequest(info, count)
}
func (r *historyRequester) SendPeerMessage(_ context.Context, request *waE2E.Message) (whatsmeow.SendResponse, error) {
	r.request = request
	return whatsmeow.SendResponse{}, r.err
}

func TestHistoryRefreshUsesRealAnchorFiftyPriorMessagesAndSeconds(t *testing.T) {
	requester := &historyRequester{}
	anchor := chat.Message{ID: "real-later-message", ChatID: "whatsapp:123@g.us", At: time.UnixMilli(1700000000123), Mine: true}
	if err := whatsapp.RequestHistory(t.Context(), requester, anchor); err != nil {
		t.Fatal(err)
	}
	protocol := requester.request.GetProtocolMessage()
	request := protocol.GetPeerDataOperationRequestMessage().GetHistorySyncOnDemandRequest()
	if protocol.GetType() != waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_MESSAGE || request.GetChatJID() != "123@g.us" || request.GetOldestMsgID() != anchor.ID || !request.GetOldestMsgFromMe() || request.GetOnDemandMsgCount() != 50 || request.GetOldestMsgTimestampMS() != anchor.At.Unix() {
		t.Fatalf("history request changed real anchor/count/time units: %+v", request)
	}
	if requester.request.GetConversation() != "" {
		t.Fatal("history refresh created user chat text")
	}
}

func TestHistoryRefreshRejectsMissingPrivateAndCancelledAnchors(t *testing.T) {
	for _, anchor := range []chat.Message{{}, {ID: "real", ChatID: "not-a-provider-chat", At: time.Unix(10, 0)}, {ID: "real", ChatID: "whatsapp:123@s.whatsapp.net", Kind: "private", At: time.Unix(10, 0)}} {
		requester := &historyRequester{}
		if err := whatsapp.RequestHistory(t.Context(), requester, anchor); !errors.Is(err, whatsapp.ErrNoHistoryAnchor) || requester.request != nil {
			t.Fatalf("invalid/private anchor requested: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	requester := &historyRequester{}
	if err := whatsapp.RequestHistory(ctx, requester, chat.Message{ID: "real", ChatID: "whatsapp:123@s.whatsapp.net", At: time.Unix(10, 0)}); !errors.Is(err, context.Canceled) || requester.request != nil {
		t.Fatal("cancelled history request sent", err)
	}
	offline := errors.New("primary phone offline")
	requester.err = offline
	if err := whatsapp.RequestHistory(t.Context(), requester, chat.Message{ID: "real", ChatID: "whatsapp:123@s.whatsapp.net", At: time.Unix(10, 0)}); !errors.Is(err, offline) {
		t.Fatal("history request cause lost", err)
	}
}

func TestHistoryRefreshCannotOpenOrPairAnUnlinkedProfile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "unopened")
	client := whatsapp.New(t.Context(), dir)
	t.Cleanup(func() { _ = client.Close() })
	if err := client.RefreshHistory(t.Context(), "whatsapp:123@s.whatsapp.net"); err == nil {
		t.Fatal("unlinked history refresh accepted")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("history refresh touched an unopened profile", err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.RefreshHistory(t.Context(), "whatsapp:123@s.whatsapp.net"); !errors.Is(err, context.Canceled) {
		t.Fatal("closed client accepted history work", err)
	}
}
