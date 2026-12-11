package ui_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

func TestNativeInlineImagesOwnDistinctPlacementsAndClearOnOverlay(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "terminal"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	m := ui.New(t.Context(), chat.NewDemo(), ui.Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 44})
	before := ansi.Strip(m.View().Content)
	if !strings.Contains(before, "The same photo, shared again") || !strings.Contains(before, "Evening light by the water") {
		t.Fatal("fixture did not render two distinct inline photo entries")
	}
	if err := m.RenderTo(file); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	placements := regexp.MustCompile(`a=p[^\x1b]*i=([0-9]+)`).FindAllStringSubmatch(string(data), -1)
	ids := map[string]bool{}
	for _, placement := range placements {
		ids[placement[1]] = true
	}
	if len(ids) < 2 {
		t.Fatalf("inline images lack distinct native placements: %v", ids)
	}
	m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	if err := m.RenderTo(file); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "zarlchat · keyboard") || strings.Count(string(data), "a=d,d=I,i=") < len(ids) || strings.Contains(string(data), "d=A") {
		t.Fatal("overlay retained or globally deleted native images")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !strings.Contains(ansi.Strip(m.View().Content), "The same photo, shared again") {
		t.Fatal("closing overlay did not restore conversation")
	}
}
