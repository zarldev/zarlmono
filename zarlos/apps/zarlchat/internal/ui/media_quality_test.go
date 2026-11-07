package ui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestNativeQualityAvatarsAndClippedPhoto(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	// The public view renders the fixture photo while the initial media command is pending.
	if !strings.Contains(ansi.Strip(m.View().Content), "Alex") {
		t.Fatal("selected conversation disappeared while loading media")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Code: 'k', Text: "k"})
	m.Update(tea.KeyPressMsg{Code: 'k', Text: "k"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	if cmd == nil {
		t.Fatal("photo command missing")
	}
	m.Update(cmd())
	if !strings.Contains(ansi.Strip(m.View().Content), "640 × 400") {
		t.Fatal("full-resolution photo metadata missing")
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "terminal"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if err := m.RenderTo(file); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "a=p,") || !strings.Contains(string(data), "w=640,h=") {
		t.Fatal("full-resolution photo did not receive a native placement")
	}
}

func TestEnterComposesOnAttachmentsAndExplicitMediaKeys(t *testing.T) {
	backend := chat.NewDemo()
	backend.Put(chat.Message{ID: "enter-photo", ChatID: "demo:alex", Sender: "Alex", Text: "Photo", Image: true, Kind: "image", At: time.Now().Add(time.Hour)}, "Alex", false, false)
	m := ui.New(t.Context(), backend, ui.Options{Demo: true})
	_, command := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if command != nil || strings.Contains(ansi.Strip(m.View().Content), "Loading image") {
		t.Fatal("Enter on photo must enter composer without opening media")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	_, command = m.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	if command == nil || !strings.Contains(ansi.Strip(m.View().Content), "Loading image") {
		t.Fatal("i did not open photo")
	}
	m.Update(command())
	if !strings.Contains(ansi.Strip(m.View().Content), "640 × 400") {
		t.Fatal("i did not use the full asset through Get")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	_, command = m.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	if command == nil || !strings.Contains(ansi.Strip(m.View().Content), "Loading image") {
		t.Fatal("v did not open photo")
	}
	m.Update(command())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape}) // return from timeline to chat list
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	_, command = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if command != nil || strings.Contains(ansi.Strip(m.View().Content), "playback") {
		t.Fatal("Enter on video must enter composer without playback")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	_, command = m.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	if command == nil {
		t.Fatal("v did not request video")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
}

func TestLogoHasOneDividerAndPlainPaneTitles(t *testing.T) {
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
	rows := strings.Split(m.View().Content, "\n")
	top := 0
	for i, row := range rows {
		if strings.Contains(ansi.Strip(row), "conversations") {
			top = i
			break
		}
	}
	if top < 2 || strings.Contains(rows[1], "─") {
		t.Fatal("extra rule above logo")
	}
	if strings.Contains(rows[top], "─") || strings.Contains(rows[top], "[messages]") {
		t.Fatal("stacked pane rule below logo divider")
	}
	if !strings.Contains(rows[top-1], "─") {
		t.Fatal("main logo divider lost")
	}
}
