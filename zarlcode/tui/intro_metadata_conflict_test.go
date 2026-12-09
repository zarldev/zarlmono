package tui_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestSessionPickerMetadataCompetingWriter(t *testing.T) {
	for _, tc := range []struct {
		name             string
		rename, conflict bool
	}{
		{"rename preserves concurrent rename", true, true},
		{"rename allows concurrent draft", true, false},
		{"unpin preserves newer pin timestamp", false, true},
		{"unpin allows concurrent draft", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui, store := localDraftPicker(t)
			ctx := t.Context()
			record, err := store.GetSession(ctx, "local")
			if err != nil {
				t.Fatal(err)
			}
			writer, err := db.Open(ctx, filepath.Join(record.Workspace, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = writer.Close() })
			if err := store.SetSessionPinned(ctx, record.ID, true, time.Unix(10, 0)); err != nil {
				t.Fatal(err)
			}
			ui.ActivateIntro(ctx)
			ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			var save tea.Cmd
			if tc.rename {
				ui.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
				ui.Update(tea.PasteMsg{Content: " revised"})
			} else {
				_, save = ui.Update(tea.KeyPressMsg{Code: 'p'})
			}
			record.PendingJSON = []byte(`"newer draft"`)
			if err := writer.SaveSessionDraft(ctx, record); err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.rename && tc.conflict:
				err = writer.RenameSession(ctx, record.ID, "Competing label")
			case tc.conflict:
				err = writer.SetSessionPinned(ctx, record.ID, true, time.Unix(20, 0))
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.rename {
				_, save = ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			if save == nil {
				t.Fatal("missing metadata command")
			}
			ui.Update(save())
			got, err := writer.GetSession(ctx, record.ID)
			if err != nil || !bytes.Equal(got.PendingJSON, record.PendingJSON) {
				t.Fatalf("newer draft not preserved: %v", err)
			}
			out := ansi.Strip(ui.View().Content)
			if strings.Contains(out, "edit was not applied") != tc.conflict {
				t.Fatalf("unexpected conflict notice:\n%s", out)
			}
			switch {
			case tc.rename && tc.conflict:
				if got.Label != "Competing label" || !strings.Contains(out, got.Label) {
					t.Fatalf("competing label not retained and refreshed: %q", got.Label)
				}
			case tc.rename:
				if got.Label != "Old revised" {
					t.Fatalf("label = %q", got.Label)
				}
			case tc.conflict:
				if !got.Pinned || got.PinnedAt.Unix() != 20 {
					t.Fatalf("competing pin lost: %t %v", got.Pinned, got.PinnedAt)
				}
			default:
				if got.Pinned {
					t.Fatal("unchanged pin not cleared")
				}
			}
		})
	}
}
