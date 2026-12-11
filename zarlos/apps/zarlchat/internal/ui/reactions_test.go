package ui_test

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func TestReceivedReactionsRenderCountsAndTrackRemoval(t *testing.T) {
	for _, width := range []int{28, 44, 100} {
		book := chat.NewBook()
		book.Put(chat.Message{ID: "target", ChatID: "chat", Sender: "Alice", Text: "reacted-to caption", At: time.Unix(100, 0)}, "Alice", false, false)
		book.React("chat", "target", []chat.Reaction{
			{SenderID: "a", Text: "👍🏽", At: time.UnixMilli(1000)},
			{SenderID: "b", Text: "👍🏽", At: time.UnixMilli(1000)},
			{SenderID: "c", Text: "👩‍💻", At: time.UnixMilli(1000)},
			{SenderID: "removed", Text: "", At: time.UnixMilli(1000)},
		})
		m := ui.New(t.Context(), &chat.Demo{Book: book}, ui.Options{Demo: true, NoImages: true})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		key(m, tea.KeyTab, "")
		view := plain(m)
		if !strings.Contains(view, "👍🏽 2") || !strings.Contains(view, "👩‍💻 1") || !strings.Contains(view, "reacted-to") || strings.Contains(view, "removed") {
			t.Fatalf("reaction summary missing or exposed tombstone at width %d: %q", width, view)
		}
		for _, line := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("reaction overflow at width %d", width)
			}
		}
		book.React("chat", "target", []chat.Reaction{{SenderID: "a", Text: "", At: time.UnixMilli(2000)}})
		key(m, '/', "/")
		key(m, tea.KeyEscape, "")
		key(m, tea.KeyTab, "")
		view = plain(m)
		if strings.Contains(view, "👍🏽 2") || !strings.Contains(view, "👍🏽 1") {
			t.Fatal("reaction removal did not update the rendered count")
		}
	}
}

func selectedSenderRow(t *testing.T, m *ui.Model) string {
	const sender = "Sender29"
	t.Helper()
	for _, row := range strings.Split(m.View().Content, "\n") {
		if strings.Contains(ansi.Strip(row), sender) {
			return ansi.Cut(row, 27, 100)
		}
	}
	t.Fatalf("selected sender %q not visible", sender)
	return ""
}

func TestActivePaneSelectionUsesDistinctSurfaceWithoutChangingSelection(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	palette, _ := theme.ByName("ansi-bbs")
	active := palette.Primary.BG()
	inactive := palette.Selection.BG()
	if active == inactive || active == "" || inactive == "" {
		t.Fatal("fixture lacks distinct active/inactive selection surfaces")
	}
	m, _ := wheelFixture(t, 100, 30)
	sidebarRow := func() string {
		return strings.Split(m.View().Content, "\n")[paneHeading(t, m, "conversations")+2]
	}
	if !strings.HasPrefix(sidebarRow(), active) || !strings.Contains(selectedSenderRow(t, m), inactive) {
		t.Fatal("initial conversations focus did not distinguish active selection")
	}
	key(m, tea.KeyTab, "")
	if !strings.HasPrefix(sidebarRow(), inactive) || !strings.Contains(selectedSenderRow(t, m), active) {
		t.Fatal("Tab did not transfer selection emphasis to history")
	}
	key(m, tea.KeyEnter, "")
	if !strings.HasPrefix(sidebarRow(), inactive) || !strings.Contains(selectedSenderRow(t, m), inactive) {
		t.Fatal("composer focus left a navigation pane falsely active")
	}
	key(m, tea.KeyEscape, "")
	wheel(m, 1, paneHeading(t, m, "conversations")+1, tea.MouseWheelDown)
	if !strings.Contains(selectedSenderRow(t, m), active) {
		t.Fatal("hover scrolling changed pane focus/emphasis")
	}
}

func TestReactionUpdatesDoNotJumpWheelAnchoredHistory(t *testing.T) {
	m, source := wheelFixture(t, 100, 30)
	y := paneHeading(t, m, "messages") + 1
	for range 8 {
		wheel(m, 80, y, tea.MouseWheelUp)
	}
	before := paneBody(t, m, "messages", 27, 73)
	source.React("wheel:00", "message-00", []chat.Reaction{{SenderID: "a", Text: "❤️", At: time.UnixMilli(1000)}})
	key(m, '/', "/")
	key(m, tea.KeyEscape, "")
	if paneBody(t, m, "messages", 27, 73) != before {
		t.Fatal("reaction added above viewport shifted wheel-browsed history")
	}
}

func TestReceivedReactionSummaryStaysBelowPhotoAndVideoCaption(t *testing.T) {
	for _, kind := range []string{"image", "video"} {
		book := chat.NewBook()
		caption := kind + "-caption"
		book.Put(chat.Message{ID: "target", ChatID: "chat", Sender: "Alice", Text: caption, Kind: kind, Image: kind == "image", Video: kind == "video", Reactions: []chat.Reaction{{SenderID: "a", Text: "❤️", At: time.UnixMilli(1000)}}}, "Alice", false, false)
		m := ui.New(t.Context(), &chat.Demo{Book: book}, ui.Options{Demo: true, NoImages: true})
		m.Update(tea.WindowSizeMsg{Width: 44, Height: 30})
		key(m, tea.KeyTab, "")
		view := plain(m)
		captionAt, reactionAt := strings.Index(view, caption), strings.Index(view, "❤️ 1")
		if captionAt < 0 || reactionAt <= captionAt {
			t.Fatalf("%s caption/reaction order lost: %q", kind, view)
		}
	}
}
