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

func TestTimelineWindowKeepsNewerContextAndManualPosition(t *testing.T) {
	backend := chat.NewDemo()
	base := time.Now().Add(time.Hour)
	for i := range 12 {
		backend.Put(chat.Message{
			ID: fmt.Sprintf("window-%02d", i), ChatID: "demo:alex", Sender: "Alex",
			Text:  fmt.Sprintf("window-%02d %s", i, strings.Repeat("wrapped words ", i%3+1)),
			At:    base.Add(time.Duration(i) * time.Minute),
			Image: i == 7, Video: i == 9,
		}, "Alex", false, false)
	}
	m := ui.New(t.Context(), backend, ui.Options{Demo: true, NoImages: true})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	key(m, tea.KeyTab, "")
	key(m, 'k', "k")
	// The selected message and newer context occupy the same viewport.
	view := plain(m)
	if !strings.Contains(view, "window-10") || !strings.Contains(view, "window-11") {
		t.Fatalf("selection hid newer message: %q", view)
	}
	key(m, 'k', "k")
	view = plain(m)
	if !strings.Contains(view, "window-09") || !strings.Contains(view, "window-10") {
		t.Fatalf("up navigation lost adjacent context: %q", view)
	}
	backend.Put(chat.Message{ID: "window-new", ChatID: "demo:alex", Sender: "Alex", Text: "WINDOW-ARRIVAL", At: base.Add(30 * time.Minute)}, "Alex", false, false)
	key(m, '/', "/") // Search refreshes the backend snapshot without moving the history selection.
	key(m, tea.KeyEsc, "")
	view = plain(m)
	for _, row := range strings.Split(view, "\n") {
		if parts := strings.SplitN(row, "│", 2); len(parts) == 2 && strings.Contains(parts[1], "WINDOW-ARRIVAL") {
			t.Fatalf("arrival jumped manual history: %q", view)
		}
	}
	if !strings.Contains(view, "window-09") {
		t.Fatalf("arrival jumped manual history: %q", view)
	}
	key(m, tea.KeyTab, "") // Narrow layouts show the list until history is focused.
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 15})
	if !strings.Contains(plain(m), "window-09") {
		t.Fatalf("resize lost selected message: %q", plain(m))
	}
	key(m, tea.KeyEnd, "")
	if !strings.Contains(plain(m), "WINDOW-ARRIVAL") {
		t.Fatal("End did not resume tail following")
	}
}

func TestNavigationFocusCyclesWithoutComposer(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	for _, press := range []tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift}, {Code: tea.KeyTab, Mod: tea.ModShift}} {
		m.Update(press)
		key(m, 'x', "x")
		if strings.Contains(plain(m), "x▏") {
			t.Fatalf("navigation entered composer on %v", press)
		}
	}
	key(m, tea.KeyEnter, "")
	text(m, "saved draft")
	key(m, tea.KeyEsc, "")
	if !strings.Contains(plain(m), "saved draft") {
		t.Fatal("Escape lost draft")
	}
	key(m, tea.KeyEnter, "")
	if !strings.Contains(plain(m), "saved draft▏") {
		t.Fatal("Enter from history did not restore composer draft")
	}
}
