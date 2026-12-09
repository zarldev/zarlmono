package tui_test

import (
	"fmt"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/db"
)

// BenchmarkSessionPickerSearch measures one character typed and erased in an
// open search. Loading the synthetic history and rendering are not timed.
func BenchmarkSessionPickerSearch(b *testing.B) {
	root := b.TempDir()
	store, err := db.Open(b.Context(), filepath.Join(root, "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })
	for i := range 4096 {
		if err := store.SaveSession(b.Context(), db.SessionRecord{
			ID: fmt.Sprintf("session-%04d", i), Workspace: fmt.Sprintf("/projects/Team-%02d", i%64),
			Label: fmt.Sprintf("Review change %04d", i), Model: "example-model", PendingJSON: []byte(`"draft"`),
		}); err != nil {
			b.Fatal(err)
		}
	}
	ui := tui.New()
	ui.SetSettings(engine.NewSettings(store, nil, nil, root))
	ui.ActivateIntro(b.Context())
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	ui.Update(tea.PasteMsg{Content: "review team-"})
	b.ReportAllocs()
	for b.Loop() {
		ui.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
		ui.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
}
