package ui_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

type recoveryBackend struct {
	*chat.Demo
	recovery               whatsapp.Recovery
	attempts, links, sends int
	started                chan struct{}
}

func (b *recoveryBackend) RetryConnection(ctx context.Context) (bool, error) {
	return b.recovery.Retry(ctx, func(op context.Context) error {
		b.attempts++
		b.SetConnection("Connecting…", "", false, true)
		defer b.Book.FinishConnectionAttempt()
		if b.started != nil {
			close(b.started)
			<-op.Done()
			return op.Err()
		}
		b.recovery.Observe(&events.Connected{})
		b.SetConnection("Connected", "", true, false)
		return nil
	})
}
func (b *recoveryBackend) PauseReconnect()                            { b.recovery.Stop() }
func (b *recoveryBackend) Connect(context.Context) error              { b.links++; return nil }
func (b *recoveryBackend) Send(context.Context, string, string) error { b.sends++; return nil }

func recoveryTick(m *ui.Model) tea.Msg {
	msg := m.Init()()
	if batch, ok := msg.(tea.BatchMsg); ok {
		return batch[0]()
	}
	return msg
}

func scheduledRetry(t *testing.T, command tea.Cmd) tea.Cmd {
	t.Helper()
	if command == nil {
		t.Fatal("foreground tick did not schedule work")
	}
	batch, ok := command().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("expected next tick and one retry command")
	}
	return batch[1]
}

func TestForegroundTickRecoversSleepWithoutLoginNoticeOrSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend := &recoveryBackend{Demo: &chat.Demo{Book: chat.NewBook()}}
		backend.recovery.Observe(&events.Connected{})
		backend.SetConnection("Connected", "", true, false)
		m := ui.New(t.Context(), backend, ui.Options{})
		tick := recoveryTick(m)
		backend.recovery.Observe(&events.KeepAliveTimeout{})
		backend.SetConnection("Connection unhealthy · reconnecting automatically", "", false, false)
		_, command := m.Update(tick)
		retry := scheduledRetry(t, command)
		// A second tick must not start another command while recovery is pending.
		_, waiting := m.Update(tick)
		if _, batch := waiting().(tea.BatchMsg); batch {
			t.Fatal("second tick scheduled overlapping recovery")
		}
		m.Update(retry())
		if backend.attempts != 1 || backend.links != 0 || backend.sends != 0 {
			t.Fatalf("attempts=%d links=%d sends=%d", backend.attempts, backend.links, backend.sends)
		}
		view := plain(m)
		if strings.Contains(view, "Connect WhatsApp") || strings.Contains(view, "Connection unhealthy") || !strings.HasSuffix(view, "●") {
			t.Fatal("automatic recovery left a login notice or offline status")
		}
	})
}

func TestForegroundRecoveryPausesOnEscapeAndCancelsOnQuit(t *testing.T) {
	for _, input := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{name: "escape", key: tea.KeyPressMsg{Code: tea.KeyEscape}},
		{name: "quit", key: tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}},
	} {
		t.Run(input.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				backend := &recoveryBackend{Demo: &chat.Demo{Book: chat.NewBook()}, started: make(chan struct{})}
				backend.recovery.Observe(&events.Connected{})
				backend.recovery.Observe(&events.Disconnected{})
				backend.SetConnection("Offline", "", false, false)
				m := ui.New(t.Context(), backend, ui.Options{})
				tick := recoveryTick(m)
				_, command := m.Update(tick)
				retry := scheduledRetry(t, command)
				done := make(chan tea.Msg, 1)
				go func() { done <- retry() }()
				<-backend.started
				m.Update(tick) // observe the real attempt's busy state before pausing
				if !backend.Snapshot().Busy {
					t.Fatal("fixture did not enter busy state")
				}
				m.Update(input.key)
				// A late cancelled completion must not overwrite the pause/quit state.
				m.Update(<-done)
				m.Update(tick)
				if !backend.recovery.Snapshot().Stopped || backend.attempts != 1 {
					t.Fatalf("recovery continued after %s", input.name)
				}
				if input.name == "escape" && !strings.Contains(plain(m), "Automatic reconnect paused") {
					t.Fatal("late completion overwrote pause status")
				}
				if input.name == "escape" {
					if backend.Snapshot().Busy {
						t.Fatal("paused attempt retained busy state")
					}
					key(m, 'c', "c")
					if !strings.Contains(plain(m), "Connect WhatsApp") {
						t.Fatal("paused attempt blocked explicit reconnect")
					}
				}
			})
		})
	}
}

func TestForegroundDoesNotRecoverDuringDemoOrManualLinkNotice(t *testing.T) {
	for _, mode := range []string{"demo", "manual-notice"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				backend := &recoveryBackend{Demo: &chat.Demo{Book: chat.NewBook()}}
				backend.recovery.Observe(&events.Connected{})
				backend.recovery.Observe(&events.Disconnected{})
				backend.SetConnection("Offline", "", false, false)
				m := ui.New(t.Context(), backend, ui.Options{Demo: mode == "demo"})
				tick := recoveryTick(m)
				if mode == "manual-notice" {
					key(m, 'c', "c")
				}
				_, command := m.Update(tick)
				if command != nil {
					if _, batch := command().(tea.BatchMsg); batch {
						t.Fatal("automatic work scheduled during demo/manual connection")
					}
				}
				if backend.attempts != 0 || backend.links != 0 {
					t.Fatal("unexpected network operation")
				}
			})
		})
	}
}
