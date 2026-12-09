package ui_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

type wheelSource struct {
	*chat.Demo
	sentChat, sentText string
}

func (s *wheelSource) Send(_ context.Context, id, text string) error {
	s.sentChat, s.sentText = id, text
	return nil
}

func wheelFixture(t *testing.T, width, height int) (*ui.Model, *wheelSource) {
	t.Helper()
	source := &wheelSource{Demo: &chat.Demo{Book: chat.NewBook()}}
	source.SetConnection("Connected", "", true, false)
	base := time.Date(2026, time.November, 1, 12, 0, 0, 0, time.UTC)
	for i := range 16 {
		id := fmt.Sprintf("wheel:%02d", i)
		source.RestoreConversation(chat.Conversation{ID: id, Name: fmt.Sprintf("Contact%02d", i), At: base.Add(-time.Duration(i) * time.Hour)})
	}
	for i := range 30 {
		source.Put(chat.Message{ID: fmt.Sprintf("message-%02d", i), ChatID: "wheel:00", Sender: fmt.Sprintf("Sender%02d", i), Text: fmt.Sprintf("message-%02d", i), At: base.Add(time.Duration(i) * time.Second)}, "Contact00", false, false)
	}
	m := ui.New(t.Context(), source, ui.Options{Demo: true, NoImages: true})
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m, source
}

func paneHeading(t *testing.T, m *ui.Model, label string) int {
	t.Helper()
	for y, row := range strings.Split(plain(m), "\n") {
		if strings.Contains(row, label) {
			return y
		}
	}
	t.Fatalf("missing pane heading %q", label)
	return 0
}

func paneBody(t *testing.T, m *ui.Model, label string, x, width int) string {
	t.Helper()
	rows := strings.Split(plain(m), "\n")
	start := paneHeading(t, m, label) + 1
	var body []string
	for _, row := range rows[start : len(rows)-6] {
		body = append(body, ansi.Cut(row, x, x+width))
	}
	return strings.Join(body, "\n")
}

func wheel(m *ui.Model, x, y int, button tea.MouseButton) {
	m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: button})
}

func TestMouseWheelTargetsHoveredPaneWithoutChangingFocusOrSelection(t *testing.T) {
	m, _ := wheelFixture(t, 100, 30)
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("terminal mouse reporting disabled")
	}
	y := paneHeading(t, m, "messages") + 1
	beforeList := paneBody(t, m, "conversations", 0, 25)
	beforeHistory := paneBody(t, m, "messages", 27, 73)
	wheel(m, 80, y, tea.MouseWheelUp) // keyboard focus is still on conversations
	if paneBody(t, m, "messages", 27, 73) == beforeHistory || paneBody(t, m, "conversations", 0, 25) != beforeList {
		t.Fatal("history hover did not scroll history independently")
	}
	// The next keyboard action still selects a conversation, not a message.
	key(m, 'j', "j")
	if !strings.Contains(strings.Split(plain(m), "\n")[25], "Contact01") {
		t.Fatal("history hover stole keyboard focus or changed conversation selection")
	}

	m, _ = wheelFixture(t, 100, 30)
	key(m, tea.KeyTab, "") // keyboard focus is now history
	beforeList = paneBody(t, m, "conversations", 0, 25)
	beforeHistory = paneBody(t, m, "messages", 27, 73)
	wheel(m, 1, y, tea.MouseWheelDown)
	if paneBody(t, m, "conversations", 0, 25) == beforeList || paneBody(t, m, "messages", 27, 73) != beforeHistory {
		t.Fatal("conversations hover did not scroll the list independently")
	}
	if !strings.Contains(strings.Split(plain(m), "\n")[25], "Contact00") {
		t.Fatal("scrolling conversations selected a different chat")
	}
	key(m, tea.KeyHome, "")
	if !strings.Contains(paneBody(t, m, "messages", 27, 73), "Sender00") {
		t.Fatal("sidebar hover stole history keyboard focus")
	}
}

func TestMouseWheelPreservesComposerAndSendTarget(t *testing.T) {
	m, source := wheelFixture(t, 100, 30)
	key(m, tea.KeyEnter, "")
	text(m, "draft")
	y := paneHeading(t, m, "messages") + 1
	wheel(m, 80, y, tea.MouseWheelUp)
	wheel(m, 1, y, tea.MouseWheelDown)
	text(m, " stays")
	if !strings.Contains(plain(m), "draft stays▏") {
		t.Fatal("wheel changed composer focus or draft")
	}
	command := key(m, tea.KeyEnter, "")
	m.Update(command())
	if source.sentChat != "wheel:00" || source.sentText != "draft stays" {
		t.Fatalf("wheel changed send target/draft: %q %q", source.sentChat, source.sentText)
	}
}

func TestMouseWheelScrollsRowsAndKeepsHistoryPositionAcrossArrivals(t *testing.T) {
	m, source := wheelFixture(t, 100, 30)
	last := source.Messages("wheel:00")[29]
	var longLines []string
	for i := range 40 {
		longLines = append(longLines, fmt.Sprintf("long-row-%02d", i))
	}
	last.Text = strings.Join(longLines, "\n")
	source.Put(last, "Contact00", false, false)
	// Refresh without changing the selected conversation or history message.
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	y := paneHeading(t, m, "messages") + 1
	before := paneBody(t, m, "messages", 27, 73)
	wheel(m, 80, y, tea.MouseWheelUp)
	if paneBody(t, m, "messages", 27, 73) == before {
		t.Fatal("wheel could not scroll within a message taller than the viewport")
	}
	scrolled := paneBody(t, m, "messages", 27, 73)
	first := source.Messages("wheel:00")[0]
	first.Text = strings.Repeat("older edited row\n", 50)
	source.Put(first, "Contact00", false, false)
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	if paneBody(t, m, "messages", 27, 73) != scrolled {
		t.Fatal("earlier edit lost the visible message's intra-message row")
	}
	for range 100 {
		wheel(m, 80, y, tea.MouseWheelUp)
	}
	atTop := paneBody(t, m, "messages", 27, 73)
	wheel(m, 80, y, tea.MouseWheelUp)
	if paneBody(t, m, "messages", 27, 73) != atTop || !strings.Contains(atTop, "Sender00") {
		t.Fatal("history did not clamp at first row")
	}
	source.Put(chat.Message{ID: "arrival", ChatID: "wheel:00", Sender: "New sender", Text: "WHEEL-ARRIVAL", At: last.At.Add(time.Hour)}, "Contact00", false, false)
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	if paneBody(t, m, "messages", 27, 73) != atTop {
		t.Fatal("new message jumped wheel-browsed history")
	}
	for range 100 {
		wheel(m, 80, y, tea.MouseWheelDown)
	}
	if !strings.Contains(paneBody(t, m, "messages", 27, 73), "WHEEL-ARRIVAL") {
		t.Fatal("wheel did not reach newest message")
	}
	source.Put(chat.Message{ID: "next-arrival", ChatID: "wheel:00", Sender: "New sender", Text: "TAIL-FOLLOW", At: last.At.Add(2 * time.Hour)}, "Contact00", false, false)
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	if !strings.Contains(paneBody(t, m, "messages", 27, 73), "TAIL-FOLLOW") {
		t.Fatal("wheel at bottom did not resume tail following")
	}
	key(m, tea.KeyTab, "")
	key(m, tea.KeyHome, "")
	if !strings.Contains(paneBody(t, m, "messages", 27, 73), "Sender00") {
		t.Fatal("keyboard navigation did not regain selection following")
	}
}

func TestMouseWheelListBoundsResizeAndFilter(t *testing.T) {
	m, _ := wheelFixture(t, 100, 30)
	y := paneHeading(t, m, "conversations") + 1
	for range 50 {
		wheel(m, 1, y, tea.MouseWheelDown)
	}
	bottom := paneBody(t, m, "conversations", 0, 25)
	wheel(m, 1, y, tea.MouseWheelDown)
	if paneBody(t, m, "conversations", 0, 25) != bottom || !strings.Contains(bottom, "Contact15") {
		t.Fatal("list did not clamp at the final visible page")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	if !strings.Contains(paneBody(t, m, "conversations", 0, 25), "Contact15") {
		t.Fatal("resize did not clamp list viewport")
	}
	key(m, '/', "/")
	text(m, "Contact00")
	if !strings.Contains(plain(m), "Contact00") || strings.Contains(paneBody(t, m, "/ Contact00", 0, 25), "Contact15") {
		t.Fatal("filtered list retained stale wheel offset")
	}
	key(m, tea.KeyEscape, "")
	if !strings.Contains(paneBody(t, m, "conversations", 0, 25), "Contact00") {
		t.Fatal("clearing filter did not restore selected conversation")
	}
}

func TestMouseWheelIgnoresNonContentAndNonVerticalWheelEvents(t *testing.T) {
	initial, _ := wheelFixture(t, 100, 30)
	heading := paneHeading(t, initial, "messages")
	for _, point := range []struct{ x, y int }{{-1, 15}, {100, 15}, {1, -1}, {1, 0}, {1, heading}, {80, heading}, {25, 15}, {26, 15}, {1, 24}, {80, 24}, {80, 27}, {80, 29}} {
		m, _ := wheelFixture(t, 100, 30)
		before := plain(m)
		wheel(m, point.x, point.y, tea.MouseWheelDown)
		if plain(m) != before {
			t.Fatalf("wheel outside content changed view at %+v", point)
		}
	}
	m, _ := wheelFixture(t, 100, 30)
	y := paneHeading(t, m, "messages") + 1
	for _, button := range []tea.MouseButton{tea.MouseLeft, tea.MouseWheelLeft, tea.MouseWheelRight} {
		before := plain(m)
		wheel(m, 80, y, button)
		if plain(m) != before {
			t.Fatalf("nonvertical wheel/button %v changed view", button)
		}
	}
}

func TestMouseWheelUsesOnlyVisiblePaneInNarrowLayout(t *testing.T) {
	m, _ := wheelFixture(t, 44, 20)
	y := paneHeading(t, m, "conversations") + 1
	before := plain(m)
	wheel(m, 40, y, tea.MouseWheelDown)
	if plain(m) == before || strings.Contains(plain(m), "messages") {
		t.Fatal("narrow list hover did not target the visible list")
	}
	key(m, tea.KeyTab, "")
	y = paneHeading(t, m, "messages") + 1
	before = plain(m)
	wheel(m, 1, y, tea.MouseWheelUp)
	if plain(m) == before || strings.Contains(plain(m), "conversations") {
		t.Fatal("narrow history hover did not target the visible history")
	}
}

func TestMouseWheelIgnoresOverlaysAndTinyLayouts(t *testing.T) {
	for _, mode := range []string{"help", "appearance", "connect", "qr", "tiny"} {
		t.Run(mode, func(t *testing.T) {
			m, source := wheelFixture(t, 100, 30)
			switch mode {
			case "help":
				key(m, '?', "?")
			case "appearance":
				m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
			case "connect":
				source.SetConnection("Offline", "", false, false)
				key(m, '/', "/")
				key(m, tea.KeyEscape, "")
				key(m, 'c', "c")
			case "qr":
				source.SetConnection("Pairing", "test-only-qr", false, true)
				key(m, '/', "/")
				key(m, tea.KeyEscape, "")
			case "tiny":
				m.Update(tea.WindowSizeMsg{Width: 20, Height: 8})
			}
			before := plain(m)
			wheel(m, 1, 15, tea.MouseWheelDown)
			wheel(m, 80, 15, tea.MouseWheelUp)
			if plain(m) != before {
				t.Fatal("wheel changed a modal/tiny view")
			}
		})
	}
}

func TestMouseWheelPreservesSelectedMessageAndExpandedPhoto(t *testing.T) {
	m, source := wheelFixture(t, 100, 30)
	photo := source.Messages("wheel:00")[28]
	photo.Image = true
	source.Put(photo, "Contact00", false, false)
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	key(m, tea.KeyTab, "")
	key(m, 'k', "k") // select message 28, the photo
	y := paneHeading(t, m, "messages") + 1
	for range 40 {
		wheel(m, 80, y, tea.MouseWheelUp)
	}
	if key(m, 'v', "v") == nil || !strings.Contains(plain(m), "Loading photo") {
		t.Fatal("wheel scrolling changed the selected message")
	}
	beforePhoto := paneBody(t, m, "messages", 27, 73)
	beforeList := paneBody(t, m, "conversations", 0, 25)
	wheel(m, 80, y, tea.MouseWheelUp)
	if paneBody(t, m, "messages", 27, 73) != beforePhoto {
		t.Fatal("wheel scrolled history behind the photo viewer")
	}
	wheel(m, 1, y, tea.MouseWheelDown)
	if paneBody(t, m, "conversations", 0, 25) == beforeList {
		t.Fatal("visible conversations did not scroll beside the photo")
	}
	key(m, 'f', "f")
	fullscreen := plain(m)
	wheel(m, 1, 2, tea.MouseWheelDown)
	wheel(m, 80, 2, tea.MouseWheelUp)
	if plain(m) != fullscreen {
		t.Fatal("fullscreen photo exposed a hidden scroll target")
	}
	key(m, tea.KeyEscape, "")
}

func TestMouseWheelHandlesEmptyAndBoundarySizePanes(t *testing.T) {
	for _, size := range []struct{ width, height int }{{28, 10}, {44, 20}, {75, 30}, {76, 30}, {100, 30}} {
		source := &chat.Demo{Book: chat.NewBook()}
		m := ui.New(t.Context(), source, ui.Options{Demo: true})
		m.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		before := plain(m)
		for _, button := range []tea.MouseButton{tea.MouseWheelUp, tea.MouseWheelDown} {
			wheel(m, 1, 3, button)
			wheel(m, size.width-1, 3, button)
		}
		if plain(m) != before {
			t.Fatalf("wheel changed empty panes at %+v", size)
		}
		key(m, tea.KeyTab, "")
		before = plain(m)
		wheel(m, size.width-1, 3, tea.MouseWheelDown)
		if plain(m) != before {
			t.Fatalf("wheel changed empty history at %+v", size)
		}
	}
}

func TestMouseWheelAnchorsHistoryWhenRetentionEvictsEarlierMessages(t *testing.T) {
	m, source := wheelFixture(t, 100, 30)
	base := source.Messages("wheel:00")[0].At
	for i := 30; i < 100; i++ {
		source.Put(chat.Message{ID: fmt.Sprintf("message-%02d", i), ChatID: "wheel:00", Sender: fmt.Sprintf("Sender%02d", i), Text: fmt.Sprintf("message-%02d", i), At: base.Add(time.Duration(i) * time.Second)}, "Contact00", false, false)
	}
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	y := paneHeading(t, m, "messages") + 1
	for range 40 {
		wheel(m, 80, y, tea.MouseWheelUp)
	}
	middle := paneBody(t, m, "messages", 27, 73)
	for i := 100; i < 103; i++ {
		source.Put(chat.Message{ID: fmt.Sprintf("message-%02d", i), ChatID: "wheel:00", Sender: fmt.Sprintf("Sender%02d", i), Text: fmt.Sprintf("message-%02d", i), At: base.Add(time.Duration(i) * time.Second)}, "Contact00", false, false)
		key(m, '/', "/")
		key(m, tea.KeyEscape, "")
		if paneBody(t, m, "messages", 27, 73) != middle {
			t.Fatalf("arrival %d shifted the retained history viewport", i)
		}
	}
	// When the anchor itself is evicted, browsing falls back to the first
	// retained rows instead of following the newest message or disappearing.
	for range 110 {
		wheel(m, 80, y, tea.MouseWheelUp)
	}
	source.Put(chat.Message{ID: "message-103", ChatID: "wheel:00", Sender: "Sender103", Text: "newest", At: base.Add(103 * time.Second)}, "Contact00", false, false)
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	if !strings.Contains(paneBody(t, m, "messages", 27, 73), "Sender04") {
		t.Fatal("evicted anchor did not fall back to the oldest retained message")
	}
}
