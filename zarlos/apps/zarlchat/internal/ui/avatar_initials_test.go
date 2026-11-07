package ui_test

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

var avatarBackground = regexp.MustCompile(`\x1b\[48;2;([0-9]+);([0-9]+);([0-9]+)m\x1b\[38;2;243;245;247m`)

func avatarRow(t *testing.T, m *ui.Model, name string) string {
	t.Helper()
	for _, row := range strings.Split(m.View().Content, "\n") {
		if strings.Contains(ansi.Strip(row), name) {
			return row
		}
	}
	t.Fatalf("conversation %q not rendered", name)
	return ""
}

func TestInitialsColoursAreStableAndFillAvatarTile(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	backend := chat.NewDemo()
	ids := []string{"person:alice", "person:bob", "person:carol", "person:dave", "person:erin"}
	for _, id := range ids {
		backend.Put(chat.Message{ID: id, ChatID: id, Sender: "Example", Text: "preview", At: time.Now()}, "Example "+strings.TrimPrefix(id, "person:"), false, false)
	}
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	colours := make(map[string]bool)
	for _, id := range ids {
		name := "Example " + strings.TrimPrefix(id, "person:")
		row := avatarRow(t, m, name)
		match := avatarBackground.FindString(row)
		if match == "" {
			t.Fatalf("%s missing initials background", name)
		}
		colours[match] = true
		rows := strings.Split(m.View().Content, "\n")
		for i, line := range rows {
			if line == row {
				if i+1 >= len(rows) || !strings.Contains(rows[i+1], match) || !strings.Contains(line, "\x1b[0m") {
					t.Fatalf("%s avatar is not a filled two-row tile", name)
				}
				break
			}
		}
	}
	if len(colours) < 3 {
		t.Fatal("initials backgrounds lack variety")
	}
	before := avatarBackground.FindString(avatarRow(t, m, "Example alice"))
	backend.Put(chat.Message{ID: "renamed", ChatID: ids[0], Sender: "Example", Text: "preview", At: time.Now()}, "Alice Changed", false, false)
	m = ui.New(t.Context(), backend, ui.Options{Demo: true})
	if after := avatarBackground.FindString(avatarRow(t, m, "Alice Changed")); before != after {
		t.Fatalf("display-name change changed identity colour: before=%q after=%q", before, after)
	}
	t.Setenv("NO_COLOR", "1")
	plain := ui.New(t.Context(), backend, ui.Options{Demo: true})
	row := avatarRow(t, plain, "Alice Changed")
	if strings.Contains(row, "\x1b") || !strings.Contains(row, "AC") {
		t.Fatal("NO_COLOR initials fallback")
	}
}

func TestInitialsColoursHaveReadableContrast(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	backend := chat.NewDemo()
	for i := range 50 {
		id := fmt.Sprintf("person:%d", i)
		backend.Put(chat.Message{ID: id, ChatID: id, Sender: "Example", At: time.Now()}, fmt.Sprintf("Person %d", i), false, false)
	}
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 320})
	luminance := func(r, g, b int) float64 {
		linear := func(v int) float64 {
			c := float64(v) / 255
			if c <= 0.04045 {
				return c / 12.92
			}
			return math.Pow((c+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
	}
	foreground := luminance(0xf3, 0xf5, 0xf7)
	seen := make(map[string]bool)
	for _, row := range strings.Split(m.View().Content, "\n") {
		match := avatarBackground.FindStringSubmatch(row)
		if len(match) != 4 || seen[match[0]] {
			continue
		}
		seen[match[0]] = true
		var r, g, b int
		fmt.Sscan(match[1], &r)
		fmt.Sscan(match[2], &g)
		fmt.Sscan(match[3], &b)
		if ratio := (foreground + 0.05) / (luminance(r, g, b) + 0.05); ratio < 4.5 {
			t.Fatalf("low contrast %s: %.2f", match[0], ratio)
		}
	}
	if len(seen) < 3 {
		t.Fatalf("insufficient visible avatar colours: %d", len(seen))
	}
}

func TestSelectedChatPreviewIsImmediatelyAboveComposer(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		rows := strings.Split(ansi.Strip(m.View().Content), "\n")
		selected := len(rows) - 5
		if !strings.Contains(rows[selected], "Alex") || !strings.Contains(rows[selected+1], "private chat") || strings.TrimSpace(rows[selected+2]) != "" {
			t.Fatalf("selected chat separated from composer at %v", size)
		}
		if rows[selected-1] != strings.Repeat("─", size[0]) {
			t.Fatalf("separator not above selected-chat header at %v", size)
		}
		if strings.Contains(rows[selected], "─") || strings.Contains(rows[selected+1], "─") {
			t.Fatal("separator splits selected-chat panel")
		}
		if strings.TrimSpace(rows[len(rows)-2]) != "" {
			t.Fatal("old composer row was not cleared")
		}
		for _, row := range rows {
			if ansi.StringWidth(row) > size[0] {
				t.Fatal("selection card overflow")
			}
		}
	}
}
