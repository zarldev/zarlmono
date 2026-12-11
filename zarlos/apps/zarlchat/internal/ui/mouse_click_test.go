package ui_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func click(m *ui.Model, x, y int, button tea.MouseButton) {
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: button})
}

func TestMouseClickSelectsScrolledCardNameAvatarAndPreview(t *testing.T) {
	for _, position := range []struct{ x, row int }{{1, 0}, {3, 0}, {8, 0}, {8, 1}} {
		m, source := wheelFixture(t, 100, 30)
		top := paneHeading(t, m, "conversations")
		for range 2 {
			wheel(m, 1, top+1, tea.MouseWheelDown)
		}
		key(m, tea.KeyTab, "") // history has focus before the list click
		click(m, position.x, top+2, tea.MouseRight)
		click(m, position.x, top+5+position.row, tea.MouseLeft) // second visible card: Contact03
		rows := strings.Split(plain(m), "\n")
		if !strings.Contains(rows[len(rows)-5], "Contact03") || !strings.Contains(rows[top+2], "Contact02") || !strings.Contains(rows[top], "conversations [active]") {
			t.Fatalf("scrolled card hit/viewport/focus incorrect at %+v: %q", position, plain(m))
		}
		if source.sentChat != "" || strings.Contains(plain(m), "Loading photo") {
			t.Fatal("conversation click sent or activated media")
		}
	}
}

func TestMouseClickPreservesPerChatDraftsAndDoesNotSend(t *testing.T) {
	m, source := wheelFixture(t, 100, 30)
	key(m, tea.KeyEnter, "")
	text(m, "zero draft")
	top := paneHeading(t, m, "conversations")
	click(m, 8, top+5, tea.MouseLeft)
	key(m, tea.KeyEnter, "")
	text(m, "one draft")
	click(m, 8, top+2, tea.MouseLeft)
	key(m, tea.KeyEnter, "")
	if !strings.Contains(plain(m), "zero draft▏") || strings.Contains(plain(m), "one draft") || source.sentChat != "" {
		t.Fatal("click changed/lost a draft or submitted text")
	}
}

func TestMouseClickHistoryMapsWrappedTextReactionAndPhotoSpans(t *testing.T) {
	for _, content := range []string{"wrapped", "reaction", "photo"} {
		t.Run(content, func(t *testing.T) {
			m, source := wheelFixture(t, 100, 30)
			last := source.Messages("wheel:00")[29]
			last.Text = strings.Repeat("wrapped row\n", 40)
			if content == "photo" {
				last.Text, last.Image = "photo-caption", true
			}
			if content == "reaction" {
				last.Reactions = []chat.Reaction{{SenderID: "actor", Text: "👍", At: time.UnixMilli(1000)}}
			}
			source.Put(last, "Contact00", false, false)
			key(m, '/', "/")
			key(m, tea.KeyEscape, "")
			key(m, tea.KeyTab, "")
			key(m, tea.KeyHome, "") // selection stays at message 0 while wheel goes to the tail
			y := paneHeading(t, m, "messages") + 1
			for range 100 {
				wheel(m, 80, y, tea.MouseWheelDown)
			}
			if content != "wrapped" {
				needle := "👍 1"
				if content == "photo" {
					needle = "photo-caption"
				}
				for row, line := range strings.Split(plain(m), "\n") {
					if strings.Contains(line, needle) {
						y = row
						if content == "photo" {
							y -= 2 // inside the photo area, not just its caption
						}
						break
					}
				}
			}
			click(m, 80, y, tea.MouseLeft)
			if strings.Contains(plain(m), "Loading photo") || source.sentChat != "" || !strings.Contains(plain(m), "messages [active]") {
				t.Fatal("history click activated media/sent text or failed to focus")
			}
			if content == "photo" {
				if key(m, 'v', "v") == nil || !strings.Contains(plain(m), "Loading photo") {
					t.Fatal("photo span click did not select the photo")
				}
				key(m, tea.KeyEscape, "")
			} else {
				key(m, 'k', "k")
				if !strings.Contains(paneBody(t, m, "messages", 27, 73), "Sender28") {
					t.Fatal("wrapped/reaction click selected the wrong message")
				}
			}
		})
	}
}

func TestMouseClickRejectsNonContentButtonsAndRelease(t *testing.T) {
	for _, point := range []struct{ x, y int }{{-1, 15}, {100, 15}, {1, -1}, {1, 0}, {25, 15}, {26, 15}, {1, 24}, {80, 27}, {80, 29}} {
		m, _ := wheelFixture(t, 100, 30)
		before := plain(m)
		click(m, point.x, point.y, tea.MouseLeft)
		if plain(m) != before {
			t.Fatalf("non-content click changed view at %+v", point)
		}
	}
	m, _ := wheelFixture(t, 100, 30)
	top := paneHeading(t, m, "conversations")
	before := plain(m)
	click(m, 8, top, tea.MouseLeft)
	click(m, 8, top+5, tea.MouseRight)
	m.Update(tea.MouseReleaseMsg{X: 8, Y: top + 5, Button: tea.MouseLeft})
	if plain(m) != before {
		t.Fatal("header/right/release input selected a conversation")
	}
	click(m, 8, top+4, tea.MouseLeft) // spacer may focus, but cannot select another card
	if !strings.Contains(strings.Split(plain(m), "\n")[25], "Contact00") {
		t.Fatal("spacer click selected another conversation")
	}
}

func TestMouseClickUsesFilteredNarrowAndEmptyPaneGeometry(t *testing.T) {
	m, _ := wheelFixture(t, 44, 20)
	key(m, '/', "/")
	text(m, "Contact1")
	key(m, tea.KeyEnter, "")
	top := paneHeading(t, m, "/ Contact1")
	wheel(m, 1, top+1, tea.MouseWheelDown)
	click(m, 40, top+2, tea.MouseLeft)
	if !strings.Contains(strings.Split(plain(m), "\n")[15], "Contact11") {
		t.Fatal("filtered/narrow click ignored the visible offset")
	}
	empty := ui.New(t.Context(), &chat.Demo{Book: chat.NewBook()}, ui.Options{Demo: true})
	empty.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	y := paneHeading(t, empty, "messages") + 1
	click(empty, 80, y, tea.MouseLeft)
	click(empty, 1, y, tea.MouseLeft)
	if !strings.Contains(plain(empty), "conversations [active]") {
		t.Fatal("blank pane click could not focus the visible list")
	}
}

func TestMouseClickIgnoresModalsAndPhotoContent(t *testing.T) {
	for _, overlay := range []string{"help", "picker", "qr", "tiny"} {
		m, source := wheelFixture(t, 100, 30)
		switch overlay {
		case "help":
			key(m, '?', "?")
		case "picker":
			m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
		case "qr":
			source.SetConnection("Pairing", "fixture-qr", false, true)
			key(m, '/', "/")
			key(m, tea.KeyEscape, "")
		case "tiny":
			m.Update(tea.WindowSizeMsg{Width: 20, Height: 8})
		}
		before := plain(m)
		click(m, 1, 15, tea.MouseLeft)
		click(m, 80, 15, tea.MouseLeft)
		if plain(m) != before {
			t.Fatalf("click passed through %s", overlay)
		}
	}
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	key(m, tea.KeyTab, "")
	key(m, 'k', "k")
	key(m, 'k', "k")
	key(m, 'v', "v")
	click(m, 80, 15, tea.MouseLeft)
	if strings.Contains(plain(m), "Loading photo") || !strings.Contains(plain(m), "messages [active]") {
		t.Fatal("click in photo viewer did not return to history")
	}
	key(m, 'v', "v") // reopen to verify sidebar selection still closes the viewer
	click(m, 8, paneHeading(t, m, "conversations")+2, tea.MouseLeft)
	if strings.Contains(plain(m), "Loading photo") || !strings.Contains(plain(m), "conversations [active]") {
		t.Fatal("clicking current conversation did not close photo and focus its pane")
	}
}
