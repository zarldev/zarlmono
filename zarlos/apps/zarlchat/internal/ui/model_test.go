package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func key(m *ui.Model, code rune, text string) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: text})
	return cmd
}
func text(m *ui.Model, s string) {
	for _, r := range s {
		key(m, r, string(r))
	}
}
func plain(m *ui.Model) string { return ansi.Strip(m.View().Content) }
func TestDemoLayoutAndSharedPalette(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	rendered := m.View().Content
	if !strings.Contains(rendered, "\x1b[38;2;") {
		t.Fatal("shared palette missing")
	}
	for _, want := range []string{"◇", "Alex", "Family", "conversations", "Bring your camera"} {
		if !strings.Contains(plain(m), want) {
			t.Fatal(want)
		}
	}
	for _, size := range [][2]int{{100, 30}, {40, 14}, {15, 5}, {160, 45}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		view := m.View().Content
		if len(strings.Split(view, "\n")) > size[1] {
			t.Fatal("height overflow")
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("width overflow %d: %q", size[0], line)
			}
		}
	}
}
func TestComposerShortcutsAreTextAndSendIsExplicit(t *testing.T) {
	backend := chat.NewDemo()
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	key(m, tea.KeyEnter, "")
	text(m, "c?hi界")
	if !strings.Contains(plain(m), "c?hi界") {
		t.Fatal("composer shortcut intercepted")
	}
	key(m, tea.KeyLeft, "")
	key(m, tea.KeyBackspace, "")
	if !strings.Contains(plain(m), "c?h▏界") {
		t.Fatal("unicode editing")
	}
	before := len(backend.Messages("demo:alex"))
	cmd := key(m, tea.KeyEnter, "")
	if cmd == nil || len(backend.Messages("demo:alex")) != before {
		t.Fatal("send not deferred")
	}
	m.Update(cmd())
	got := backend.Messages("demo:alex")
	if len(got) != before+1 || got[len(got)-1].Text != "c?h界" {
		t.Fatalf("send: %+v", got)
	}
}
func TestImageAndStaleResults(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	key(m, tea.KeyTab, "")
	key(m, 'k', "k")
	key(m, 'k', "k")
	cmd := key(m, 'i', "i")
	if cmd == nil {
		t.Fatal("image command missing")
	}
	result := cmd()
	m.Update(result)
	if !strings.Contains(m.View().Content, "▀") {
		t.Fatal("fallback image missing")
	}
	key(m, 'f', "f")
	if !strings.Contains(plain(m), "640 × 400") {
		t.Fatal("image metadata")
	}
	key(m, tea.KeyEscape, "")
	m.Update(result)
	if strings.Contains(plain(m), "640 × 400") {
		t.Fatal("stale image reopened")
	}
}
func TestFilterAndDraftIsolation(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	key(m, tea.KeyEnter, "")
	text(m, "Alex draft")
	key(m, tea.KeyEscape, "")
	key(m, tea.KeyEscape, "")
	key(m, 'j', "j")
	key(m, tea.KeyTab, "")
	key(m, tea.KeyEnter, "") // Composer is explicit even on Family's video.
	text(m, "Family draft")
	view := plain(m)
	if !strings.Contains(view, "Family draft") || strings.Contains(view, "Alex draft") {
		t.Fatal("draft crossed chat")
	}
	key(m, tea.KeyEscape, "")
	key(m, tea.KeyEscape, "")
	key(m, 'k', "k")
	if !strings.Contains(plain(m), "Alex draft") {
		t.Fatal("draft lost")
	}
	key(m, '/', "/")
	text(m, "Family")
	key(m, tea.KeyEnter, "")
	if strings.Contains(plain(m), "Weekend plans") {
		t.Fatal("filter")
	}
}

type connectionSpy struct {
	*chat.Demo
	calls int
}

func (s *connectionSpy) Connect(context.Context) error { s.calls++; return nil }
func TestConnectRequiresConsent(t *testing.T) {
	backend := &connectionSpy{Demo: chat.NewDemo()}
	backend.SetConnection("Disconnected", "", false, false)
	m := ui.New(t.Context(), backend, ui.Options{})
	_ = m.View()
	if backend.calls != 0 {
		t.Fatal("automatic connection")
	}
	key(m, 'c', "c")
	if !strings.Contains(plain(m), "NOT encrypted at rest") {
		t.Fatal("consent missing")
	}
	key(m, tea.KeyEscape, "")
	if backend.calls != 0 {
		t.Fatal("cancel connected")
	}
	key(m, 'c', "c")
	cmd := key(m, tea.KeyEnter, "")
	if cmd == nil || backend.calls != 0 {
		t.Fatal("connect not deferred")
	}
	m.Update(cmd())
	if backend.calls != 1 {
		t.Fatal("connection")
	}
}
