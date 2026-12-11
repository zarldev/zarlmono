package whatsapp_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"go.mau.fi/whatsmeow/types/events"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

func TestRecoveryRequiresAuthenticationAndRecoversHealthLoss(t *testing.T) {
	for _, loss := range []struct {
		name  string
		event any
	}{
		{name: "disconnect", event: &events.Disconnected{}},
		{name: "half-open-after-sleep", event: &events.KeepAliveTimeout{}},
	} {
		t.Run(loss.name, func(t *testing.T) {
			var recovery whatsapp.Recovery
			connects := 0
			connect := func(context.Context) error { connects++; return nil }
			recovery.Observe(loss.event)
			if attempted, err := recovery.Retry(t.Context(), connect); attempted || err != nil {
				t.Fatalf("unlinked retry = %v, %v", attempted, err)
			}
			recovery.Observe(&events.Connected{})
			recovery.Observe(loss.event)
			if attempted, err := recovery.Retry(t.Context(), connect); !attempted || err != nil {
				t.Fatalf("linked retry = %v, %v", attempted, err)
			}
			if connects != 1 || recovery.Snapshot().Pending {
				t.Fatalf("connects=%d state=%+v", connects, recovery.Snapshot())
			}
		})
	}
}

func TestRecoveryBackoffCapsAndResetsAfterSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var recovery whatsapp.Recovery
		recovery.Observe(&events.Connected{})
		recovery.Observe(&events.Disconnected{})
		offline := errors.New("network offline")
		fail := func(context.Context) error { return offline }
		for _, delay := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second} {
			if attempted, err := recovery.Retry(t.Context(), fail); !attempted || !errors.Is(err, offline) {
				t.Fatalf("retry = %v, %v", attempted, err)
			}
			// Repeated network/keepalive events must not bypass the existing backoff.
			recovery.Observe(&events.KeepAliveTimeout{})
			time.Sleep(delay - time.Millisecond)
			if attempted, err := recovery.Retry(t.Context(), fail); attempted || err != nil {
				t.Fatalf("early retry at %s = %v, %v", delay, attempted, err)
			}
			time.Sleep(time.Millisecond)
		}
		if attempted, err := recovery.Retry(t.Context(), func(context.Context) error {
			recovery.Observe(&events.Connected{})
			return nil
		}); !attempted || err != nil {
			t.Fatalf("recovery = %v, %v", attempted, err)
		}
		recovery.Observe(&events.Disconnected{})
		if attempted, err := recovery.Retry(t.Context(), fail); !attempted || !errors.Is(err, offline) {
			t.Fatalf("new loss = %v, %v", attempted, err)
		}
		time.Sleep(time.Second)
		if attempted, err := recovery.Retry(t.Context(), fail); !attempted || !errors.Is(err, offline) {
			t.Fatalf("reset backoff = %v, %v", attempted, err)
		}
	})
}

func TestRecoveryTerminalEventsStayStoppedUntilExplicitReset(t *testing.T) {
	for _, terminal := range []struct {
		name  string
		event any
	}{
		{name: "logout", event: &events.LoggedOut{}},
		{name: "refused", event: &events.ConnectFailure{}},
		{name: "stream-error", event: &events.StreamError{}},
		{name: "stream-replaced", event: &events.StreamReplaced{}},
		{name: "outdated", event: &events.ClientOutdated{}},
		{name: "restricted", event: &events.TemporaryBan{}},
	} {
		t.Run(terminal.name, func(t *testing.T) {
			var recovery whatsapp.Recovery
			recovery.Observe(&events.Connected{})
			recovery.Observe(terminal.event)
			for _, stale := range []any{&events.Disconnected{}, &events.KeepAliveTimeout{}, &events.KeepAliveRestored{}, &events.Connected{}} {
				state := recovery.Observe(stale)
				if !state.Stopped || state.Pending {
					t.Fatalf("late %T rearmed recovery: %+v", stale, state)
				}
			}
			connect := func(context.Context) error { return nil }
			if attempted, err := recovery.Retry(t.Context(), connect); attempted || err != nil {
				t.Fatalf("terminal retry = %v, %v", attempted, err)
			}
			recovery.Reset()
			recovery.Observe(&events.Disconnected{})
			if attempted, err := recovery.Retry(t.Context(), connect); attempted || err != nil {
				t.Fatalf("reset without authentication retried = %v, %v", attempted, err)
			}
			recovery.Observe(&events.Connected{})
			recovery.Observe(&events.Disconnected{})
			if attempted, err := recovery.Retry(t.Context(), connect); !attempted || err != nil {
				t.Fatalf("explicit recovery = %v, %v", attempted, err)
			}
		})
	}
}

func TestRecoveryRestoredHeartbeatAvoidsUnnecessaryReconnect(t *testing.T) {
	var recovery whatsapp.Recovery
	recovery.Observe(&events.Connected{})
	recovery.Observe(&events.KeepAliveTimeout{})
	recovery.Observe(&events.KeepAliveRestored{})
	if attempted, err := recovery.Retry(t.Context(), func(context.Context) error {
		t.Fatal("healthy connection was retired")
		return nil
	}); attempted || err != nil {
		t.Fatalf("restored retry = %v, %v", attempted, err)
	}
}

func TestRecoverySerializesAndCancelsActiveRetry(t *testing.T) {
	for _, stop := range []struct {
		name string
		run  func(*whatsapp.Recovery, context.CancelFunc)
	}{
		{name: "pause", run: func(r *whatsapp.Recovery, _ context.CancelFunc) { r.Stop() }},
		{name: "terminal", run: func(r *whatsapp.Recovery, _ context.CancelFunc) { r.Observe(&events.LoggedOut{}) }},
		{name: "caller", run: func(_ *whatsapp.Recovery, cancel context.CancelFunc) { cancel() }},
	} {
		t.Run(stop.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var recovery whatsapp.Recovery
				recovery.Observe(&events.Connected{})
				recovery.Observe(&events.Disconnected{})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				started, done := make(chan struct{}), make(chan error, 1)
				go func() {
					_, err := recovery.Retry(ctx, func(op context.Context) error {
						close(started)
						<-op.Done()
						return op.Err()
					})
					done <- err
				}()
				<-started
				if attempted, err := recovery.Retry(t.Context(), func(context.Context) error {
					t.Fatal("concurrent retry")
					return nil
				}); attempted || err != nil {
					t.Fatalf("overlapping retry = %v, %v", attempted, err)
				}
				stop.run(&recovery, cancel)
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatalf("active retry = %v", err)
				}
				if state := recovery.Snapshot(); !state.Stopped || state.Pending {
					t.Fatalf("cancelled state = %+v", state)
				}
			})
		})
	}
}

func TestRecoveryDoesNotLoseDisconnectDuringSuccessfulAttempt(t *testing.T) {
	var recovery whatsapp.Recovery
	recovery.Observe(&events.Connected{})
	recovery.Observe(&events.Disconnected{})
	_, err := recovery.Retry(t.Context(), func(context.Context) error {
		recovery.Observe(&events.Connected{})
		recovery.Observe(&events.Disconnected{})
		return nil
	})
	if err != nil || !recovery.Snapshot().Pending {
		t.Fatalf("new disconnect lost: state=%+v err=%v", recovery.Snapshot(), err)
	}
}

func TestAutomaticRetryNeverOpensFreshProfileAndStopsAfterClose(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "unlinked")
	client := whatsapp.New(t.Context(), dir)
	defer client.Close()
	if attempted, err := client.RetryConnection(t.Context()); attempted || err != nil {
		t.Fatalf("fresh retry = %v, %v", attempted, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("automatic retry touched profile: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if attempted, err := client.RetryConnection(t.Context()); attempted || !errors.Is(err, context.Canceled) {
		t.Fatalf("retry after close = %v, %v", attempted, err)
	}
}

func TestRecoveryRejectsCancelledCallerWithoutDialing(t *testing.T) {
	var recovery whatsapp.Recovery
	recovery.Observe(&events.Connected{})
	recovery.Observe(&events.Disconnected{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if attempted, err := recovery.Retry(ctx, func(context.Context) error {
		t.Fatal("cancelled caller dialed")
		return nil
	}); attempted || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled retry = %v, %v", attempted, err)
	}
}
