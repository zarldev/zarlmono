package tui_test

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestSessionPickerDeleteActiveSelection(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		switchActive                  bool
		rejectTrigger                 string
		wantSessionErr, wantActiveErr error
		wantActive                    string
	}{
		{name: "selected", wantSessionErr: db.ErrNotFound, wantActiveErr: db.ErrNotFound},
		{name: "switched while confirming", switchActive: true, wantSessionErr: db.ErrNotFound, wantActive: "other"},
		{name: "cleanup rejected", rejectTrigger: `CREATE TRIGGER reject_cleanup BEFORE DELETE ON settings
			WHEN OLD.key = 'active_session' BEGIN SELECT RAISE(ABORT, 'reject cleanup'); END`, wantActive: "local"},
		{name: "session deletion rejected", rejectTrigger: `CREATE TRIGGER reject_delete BEFORE DELETE ON sessions
			BEGIN SELECT RAISE(ABORT, 'reject delete'); END`, wantActive: "local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ui, store := localDraftPicker(t)
			ctx := t.Context()
			record, err := store.GetSession(ctx, "local")
			if err != nil {
				t.Fatal(err)
			}
			for _, scope := range []string{record.Workspace, "", "/unrelated"} {
				if err := store.SetSetting(ctx, scope, "active_session", record.ID); err != nil {
					t.Fatal(err)
				}
			}
			ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			ui.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
			if tc.switchActive {
				if err := store.SaveActiveSession(ctx, db.SessionRecord{ID: "other", Workspace: record.Workspace}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.rejectTrigger != "" {
				if _, err := store.DB().ExecContext(ctx, tc.rejectTrigger); err != nil {
					t.Fatal(err)
				}
			}
			_, cmd := ui.Update(tea.KeyPressMsg{Code: 'y'})
			if cmd == nil {
				t.Fatal("missing confirmed delete command")
			}
			ui.Update(cmd())
			if _, err := store.GetSession(ctx, record.ID); !errors.Is(err, tc.wantSessionErr) {
				t.Errorf("deleted session: got %v, want %v", err, tc.wantSessionErr)
			}
			active, err := store.GetSettingExact(ctx, record.Workspace, "active_session")
			if !errors.Is(err, tc.wantActiveErr) || active != tc.wantActive {
				t.Errorf("workspace selection = %q, %v; want %q, %v", active, err, tc.wantActive, tc.wantActiveErr)
			}
			for _, scope := range []string{"", "/unrelated"} {
				if got, err := store.GetSettingExact(ctx, scope, "active_session"); err != nil || got != record.ID {
					t.Errorf("selection outside workspace %q = %q, %v; want %q", scope, got, err, record.ID)
				}
			}
		})
	}
}
