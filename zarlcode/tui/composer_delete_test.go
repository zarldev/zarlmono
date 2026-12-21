package tui_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/tui"
)

func TestComposerDeleteForward(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{
		{Code: tea.KeyDelete},
		{Code: tea.KeyDelete, Mod: tea.ModShift},
	} {
		t.Run(key.String(), func(t *testing.T) {
			for _, tt := range []struct {
				name   string
				text   string
				left   int
				want   string
				insert string
			}{
				{name: "empty", want: "", insert: "X"},
				{name: "end", text: "abc", want: "abc", insert: "abcX"},
				{name: "start", text: "abc", left: 3, want: "bc", insert: "Xbc"},
				{name: "middle", text: "abc", left: 2, want: "ac", insert: "aXc"},
				{name: "last", text: "abc", left: 1, want: "ab", insert: "abX"},
				{name: "unicode", text: "a🙂界b", left: 3, want: "a界b", insert: "aX界b"},
				{name: "newline", text: "a\nb", left: 2, want: "ab", insert: "aXb"},
			} {
				t.Run(tt.name, func(t *testing.T) {
					ui := tui.New()
					step := func(msg tea.Msg) {
						model, _ := ui.Update(msg)
						ui = model.(*tui.UI)
					}
					step(tea.PasteMsg{Content: tt.text})
					for range tt.left {
						step(tea.KeyPressMsg{Code: tea.KeyLeft})
					}
					step(key)
					if got := ui.ComposerText(); got != tt.want {
						t.Fatalf("after delete = %q, want %q", got, tt.want)
					}
					step(tea.KeyPressMsg{Code: 'X', Text: "X"})
					if got := ui.ComposerText(); got != tt.insert {
						t.Fatalf("insert at preserved cursor = %q, want %q", got, tt.insert)
					}
				})
			}
		})
	}
}

func TestBrowseComposerDeletion(t *testing.T) {
	for _, tc := range []struct {
		key  tea.KeyPressMsg
		want string
	}{
		{tea.KeyPressMsg{Code: tea.KeyBackspace}, "aXd"},
		{tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModShift}, "aXd"},
		{tea.KeyPressMsg{Code: tea.KeyDelete}, "a🙂X"},
		{tea.KeyPressMsg{Code: tea.KeyDelete, Mod: tea.ModShift}, "a🙂X"},
	} {
		t.Run(tc.key.String(), func(t *testing.T) {
			ui := tui.New()
			ui.Update(tea.PasteMsg{Content: "a🙂d"})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			ui.Update(tc.key)
			ui.Update(tea.KeyPressMsg{Code: 'x', Text: "X", Mod: tea.ModShift})
			if got := ui.ComposerText(); got != tc.want {
				t.Fatalf("after deletion and insertion = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPromptShiftDeletion(t *testing.T) {
	for _, editor := range []string{"intro", "composer"} {
		t.Run(editor, func(t *testing.T) {
			ui := tui.New()
			text := ui.ComposerText
			if editor == "intro" {
				ui.OpenIntro("/tmp/ws")
				text = ui.IntroPrompt
			}
			ui.Update(tea.PasteMsg{Content: "ac"})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
			ui.Update(tea.KeyPressMsg{Code: 'b', Text: "B", Mod: tea.ModShift})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModShift})
			if got := text(); got != "ac" {
				t.Fatalf("after shift+backspace = %q, want ac", got)
			}
			ui.Update(tea.KeyPressMsg{Code: tea.KeyDelete, Mod: tea.ModShift})
			if got := text(); got != "a" {
				t.Fatalf("after shift+delete = %q, want a", got)
			}
		})
	}
}
