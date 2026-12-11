package ui_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

type historySource struct {
	*chat.Demo
	requests []string
	started  chan string
	err      error
}

func (s *historySource) RefreshHistory(ctx context.Context, id string) error {
	s.requests = append(s.requests, id)
	if s.started != nil {
		s.started <- id
		<-ctx.Done()
		return ctx.Err()
	}
	return s.err
}

func historyModel(t *testing.T, options ui.Options) (*ui.Model, *historySource) {
	t.Helper()
	source := &historySource{Demo: &chat.Demo{Book: chat.NewBook()}}
	source.SetConnection("Connected", "", true, false)
	source.Put(chat.Message{ID: "a-message", ChatID: "a", Text: "A history", At: time.Unix(100, 0)}, "A", false, false)
	source.Put(chat.Message{ID: "b-message", ChatID: "b", Text: "B history", At: time.Unix(50, 0)}, "B", false, false)
	return ui.New(t.Context(), source, options), source
}

func historyCommand(t *testing.T, command tea.Cmd) tea.Cmd {
	t.Helper()
	if command == nil {
		t.Fatal("history command missing")
	}
	batch, ok := command().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("expected next tick and one history command")
	}
	return batch[1]
}

func TestHistoryRefreshRunsOncePerOpenedConversationAndExplicitRRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, source := historyModel(t, ui.Options{})
		tick := recoveryTick(m)
		_, command := m.Update(tick)
		request := historyCommand(t, command)
		_, pending := m.Update(tick)
		if _, batch := pending().(tea.BatchMsg); batch {
			t.Fatal("history request overlapped itself")
		}
		m.Update(request())
		_, idle := m.Update(tick)
		if _, batch := idle().(tea.BatchMsg); batch || !slices.Equal(source.requests, []string{"a"}) {
			t.Fatal("automatic history refresh repeated after completion")
		}
		manual := key(m, 'r', "r")
		if manual == nil {
			t.Fatal("manual history retry missing")
		}
		m.Update(manual())
		if !slices.Equal(source.requests, []string{"a", "a"}) || !strings.Contains(plain(m), "Phone history requested") {
			t.Fatal("r did not explicitly retry history")
		}
		key(m, tea.KeyEnter, "")
		key(m, 'r', "r")
		if !strings.Contains(plain(m), "r▏") || len(source.requests) != 2 {
			t.Fatal("r was intercepted while composing")
		}
		click(m, 8, paneHeading(t, m, "conversations")+5, tea.MouseLeft)
		_, command = m.Update(tick)
		m.Update(historyCommand(t, command)())
		if !slices.Equal(source.requests, []string{"a", "a", "b"}) {
			t.Fatal("opening another conversation did not request its history")
		}
	})
}

func TestHistoryRefreshCancelsOnChatSwitchOrQuitAndIgnoresLateCompletion(t *testing.T) {
	for _, action := range []string{"switch", "quit"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, source := historyModel(t, ui.Options{})
				source.started = make(chan string, 1)
				tick := recoveryTick(m)
				_, command := m.Update(tick)
				request := historyCommand(t, command)
				result, finished := make(chan tea.Msg, 1), make(chan struct{})
				go func() { result <- request(); close(finished) }()
				t.Cleanup(func() { m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}); <-finished })
				<-source.started
				if action == "switch" {
					click(m, 8, paneHeading(t, m, "conversations")+5, tea.MouseLeft)
				} else {
					m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
				}
				m.Update(<-result)
				if len(source.requests) != 1 || strings.Contains(plain(m), "Phone history unavailable") {
					t.Fatal("late cancelled completion overwrote current state")
				}
			})
		})
	}
}

func TestAutomaticHistoryRefreshSkipsDemoDisconnectedPrivateAndModalStates(t *testing.T) {
	for _, mode := range []string{"demo", "disconnected", "private", "modal", "search"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, source := historyModel(t, ui.Options{Demo: mode == "demo"})
				switch mode {
				case "disconnected":
					source.SetConnection("Offline", "", false, false)
				case "private":
					source.MarkPrivate("a")
				case "search":
					key(m, '/', "/")
				case "modal":
					key(m, '?', "?")
				}
				_, command := m.Update(recoveryTick(m))
				if _, batch := command().(tea.BatchMsg); batch || len(source.requests) != 0 {
					t.Fatal("automatic history work scheduled in excluded state")
				}
			})
		})
	}
}
