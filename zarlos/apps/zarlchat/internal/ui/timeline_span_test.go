package ui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestTimelineNavigationShowsEntireFittingSelectedMessage(t *testing.T) {
	backend := chat.NewDemo()
	base := time.Date(2026, time.October, 29, 12, 0, 0, 0, time.UTC)
	for i := range 9 {
		backend.Put(chat.Message{
			ID: fmt.Sprintf("span-%d", i), ChatID: "span-chat", Sender: fmt.Sprintf("Sender-%d", i),
			Text: fmt.Sprintf("body-%d-first\nbody-%d-last", i, i), At: base.Add(time.Duration(i) * time.Minute),
		}, "Spans", false, false)
	}
	m := ui.New(t.Context(), backend, ui.Options{Demo: true, NoImages: true})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for range 3 {
		key(m, 'j', "j") // The new conversation follows the demo's three seeded chats.
	}
	key(m, tea.KeyTab, "")
	check := func(i int) {
		t.Helper()
		view := plain(m)
		for _, want := range []string{fmt.Sprintf("Sender-%d", i), fmt.Sprintf("body-%d-first", i), fmt.Sprintf("body-%d-last", i)} {
			if !strings.Contains(view, want) {
				t.Fatalf("selected message %d clipped %q: %q", i, want, view)
			}
		}
	}
	for i := 8; i >= 2; i-- {
		check(i)
		if i == 7 && !strings.Contains(plain(m), "body-8-last") {
			t.Fatal("up navigation scrolled away fitting newer context")
		}
		if i > 2 {
			key(m, 'k', "k")
		}
	}
	// A fitting message stays fully visible when returning toward the tail, too.
	for i := 3; i <= 8; i++ {
		key(m, 'j', "j")
		check(i)
	}
	key(m, 'k', "k")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 18})
	check(7)
	key(m, tea.KeyEnd, "")
	check(8)
}
