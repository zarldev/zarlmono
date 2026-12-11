package ui_test

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestSelectionDoesNotRecolorAvatarResources(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	row := func() string {
		t.Helper()
		for _, line := range strings.Split(m.View().Content, "\n") {
			plain := ansi.Strip(line)
			if strings.Contains(plain, "Alex") && strings.Contains(ansi.Cut(plain, 8, 20), "Alex") {
				return line
			}
		}
		t.Fatal("sidebar identity row missing")
		return ""
	}
	selected := uv.NewScreenBuffer(100, 1)
	uv.NewStyledString(row()).Draw(selected, selected.Bounds())
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	unselected := uv.NewScreenBuffer(100, 1)
	uv.NewStyledString(row()).Draw(unselected, unselected.Bounds())
	for x := 2; x < 6; x++ {
		if !reflect.DeepEqual(selected.CellAt(x, 0).Style, unselected.CellAt(x, 0).Style) {
			t.Fatalf("selection recolored avatar cell %d", x)
		}
	}
	if selected.CellAt(8, 0).Style.Bg == nil || reflect.DeepEqual(selected.CellAt(8, 0).Style.Bg, selected.CellAt(2, 0).Style.Bg) {
		t.Fatal("selection surface must distinguish text cells from identity colors")
	}
}
