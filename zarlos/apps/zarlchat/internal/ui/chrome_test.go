package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestThemeCycleAndChromeGeometry(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true, Theme: "terminal-green", ASCII: true})
	before := m.View().Content
	rows := strings.Split(ansi.Strip(before), "\n")
	if !strings.HasSuffix(rows[len(rows)-1], "~") || strings.Contains(before, "▓") {
		t.Fatal("ASCII chrome or connection status")
	}
	key(m, tea.KeyEnter, "")
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if !strings.Contains(plain(m), "theme appearance") {
		t.Fatal("theme picker unavailable in composer")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if !strings.Contains(plain(m), "selected:") {
		t.Fatal("theme preview unavailable")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	text(m, "safe")
	if !strings.Contains(plain(m), "safe") {
		t.Fatal("theme picker consumed composer text")
	}
	for _, size := range [][2]int{{40, 14}, {80, 24}, {100, 30}, {160, 45}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, line := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("geometry overflow %dx%d: %q", size[0], size[1], line)
			}
		}
	}
}

func TestNoColorChrome(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true, NoImages: true})
	lines := strings.Split(m.View().Content, "\n")
	for _, line := range append(lines[:1], lines[len(lines)-5:]...) {
		if strings.Contains(line, "\x1b[38;2;") || strings.Contains(line, "\x1b[48;2;") {
			t.Fatal("chrome ignored NO_COLOR")
		}
	}
}
