package chat_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func TestFinishingConnectionAttemptClearsBusyWithoutOverwritingResult(t *testing.T) {
	book := chat.NewBook()
	for _, result := range []struct {
		status, qr string
		connected  bool
	}{
		{status: "Connecting…"},
		{status: "Session revoked · restart to link again"},
		{status: "Connected", connected: true},
		{status: "Pairing", qr: "ephemeral-code"},
	} {
		t.Run(result.status, func(t *testing.T) {
			book.SetConnection(result.status, result.qr, result.connected, true)
			book.FinishConnectionAttempt()
			state := book.Snapshot()
			if state.Busy || state.Status != result.status || state.QR != result.qr || state.Connected != result.connected {
				t.Fatalf("attempt cleanup overwrote connection result: %+v", state)
			}
		})
	}
}
