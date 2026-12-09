package ui_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func inlinePhoto(t *testing.T, width int) (*ui.Model, *chat.Demo) {
	t.Helper()
	source := chat.NewDemo()
	m := ui.New(t.Context(), source, ui.Options{Demo: true, NoImages: true})
	m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	key(m, tea.KeyTab, "")
	key(m, 'k', "k")
	key(m, 'k', "k") // the second photo, ID 8
	return m, source
}

func visibleImageCell(t *testing.T, m *ui.Model, width int) (int, int) {
	t.Helper()
	x := 8
	if width >= 76 {
		x += min(32, max(24, width/4)) + 2
	}
	rows := strings.Split(plain(m), "\n")
	for y := paneHeading(t, m, "messages") + 1; y < len(rows)-6; y++ {
		if strings.Contains(ansi.Cut(rows[y], x, x+1), "▀") {
			return x, y
		}
	}
	t.Fatal("inline image pixels missing")
	return 0, 0
}

func TestClickInlineImageOpensViewerInWideNarrowAndClippedLayouts(t *testing.T) {
	for _, size := range []struct {
		width   int
		clipped bool
	}{{100, false}, {44, false}, {100, true}} {
		m, _ := inlinePhoto(t, size.width)
		if size.clipped {
			wheel(m, size.width-2, paneHeading(t, m, "messages")+1, tea.MouseWheelDown)
		}
		x, y := visibleImageCell(t, m, size.width)
		_, command := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if command == nil || !strings.Contains(plain(m), "Loading photo") {
			t.Fatalf("image click did not activate viewer at %+v", size)
		}
		m.Update(command())
		if !strings.Contains(plain(m), "640 × 400") {
			t.Fatal("image click command did not load the selected full photo")
		}
		key(m, tea.KeyEscape, "")
	}
}

func TestImageClickExcludesCaptionReactionsAvatarPaddingAndOtherButtons(t *testing.T) {
	for _, target := range []string{"caption", "reaction", "avatar", "right-padding", "right-button", "release"} {
		m, source := inlinePhoto(t, 100)
		source.React("demo:alex", "8", []chat.Reaction{{SenderID: "actor", Text: "👍", At: time.UnixMilli(1000)}})
		key(m, '/', "/")
		key(m, tea.KeyEscape, "")
		x, y := visibleImageCell(t, m, 100)
		button := tea.MouseLeft
		switch target {
		case "caption", "reaction":
			needle := "The same photo, shared again"
			if target == "reaction" {
				needle = "👍 1"
			}
			for row, text := range strings.Split(plain(m), "\n") {
				if strings.Contains(text, needle) {
					y = row
					break
				}
			}
		case "avatar":
			x = 30 // inside the sender tile, left of image indentation
		case "right-padding":
			x = 99
		case "right-button":
			button = tea.MouseRight
		}
		if target == "release" {
			m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: button})
		} else {
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: button})
		}
		if strings.Contains(plain(m), "Loading photo") || strings.Contains(plain(m), "640 × 400") {
			t.Fatalf("%s click incorrectly activated the image", target)
		}
	}
}

func TestImageClickRetainsCancellationAndStaleResultProtection(t *testing.T) {
	m, _ := inlinePhoto(t, 100)
	x, y := visibleImageCell(t, m, 100)
	_, command := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if command == nil {
		t.Fatal("image command missing")
	}
	result := command()
	key(m, tea.KeyEscape, "")
	m.Update(result)
	if strings.Contains(plain(m), "640 × 400") {
		t.Fatal("late image result reopened a cancelled mouse view")
	}
}

func TestPhotoPlaceholderClickRequestsViewerWithoutSending(t *testing.T) {
	m, source := wheelFixture(t, 100, 30)
	last := source.Messages("wheel:00")[29]
	last.Image, last.Kind = true, "image"
	source.Put(last, "Contact00", false, false)
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	y := -1
	for row, text := range strings.Split(plain(m), "\n") {
		if strings.Contains(text, "Photo") {
			y = row
			break
		}
	}
	if y < 0 {
		t.Fatal("photo placeholder missing")
	}
	_, command := m.Update(tea.MouseClickMsg{X: 36, Y: y, Button: tea.MouseLeft})
	if command == nil || !strings.Contains(plain(m), "Loading photo") || source.sentChat != "" {
		t.Fatal("placeholder click did not request a photo viewer safely")
	}
	key(m, tea.KeyEscape, "")
}
