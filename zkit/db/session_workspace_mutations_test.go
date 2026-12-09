package db_test

import (
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestClearAbsentWorkspaceSession(t *testing.T) {
	for _, tc := range []struct {
		name, active           string
		recreated              bool
		wantErr, wantActiveErr error
	}{
		{name: "stale pointer", active: "gone", wantActiveErr: db.ErrNotFound},
		{name: "switched pointer", active: "new"},
		{name: "row reappeared", active: "gone", recreated: true, wantErr: db.ErrCheckpointConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openTempStore(t)
			ctx := t.Context()
			observed, err := store.SessionVersion(ctx, "gone")
			if err != nil {
				t.Fatal(err)
			}
			for _, ws := range []string{"/work", "/other", ""} {
				if err := store.SetSetting(ctx, ws, "active_session", tc.active); err != nil {
					t.Fatal(err)
				}
			}
			if tc.recreated {
				if err := store.SaveSession(ctx, db.SessionRecord{ID: "gone", Workspace: "/work"}); err != nil {
					t.Fatal(err)
				}
			}
			err = store.DeleteSessionAndClearActiveVersioned(ctx, "/work", "gone", observed)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("clear: %v, want %v", err, tc.wantErr)
			}
			if tc.recreated {
				if _, err := store.GetSession(ctx, "gone"); err != nil {
					t.Fatalf("recreated row lost: %v", err)
				}
			}
			for _, ws := range []string{"/work", "/other", ""} {
				var wantErr error
				if ws == "/work" {
					wantErr = tc.wantActiveErr
				}
				got, err := store.GetSettingExact(ctx, ws, "active_session")
				if !errors.Is(err, wantErr) || (err == nil && got != tc.active) {
					t.Fatalf("selection in %q: %q, %v", ws, got, err)
				}
			}
		})
	}
}

func TestWorkspaceSessionMutationsRejectWrongOwner(t *testing.T) {
	store := openTempStore(t)
	ctx := t.Context()
	r := db.SessionRecord{ID: "same-id", Workspace: "/owner", Label: "Original"}
	if err := store.SaveActiveSession(ctx, r); err != nil {
		t.Fatal(err)
	}
	observed, err := store.SessionVersion(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, workspace := range []string{"/other", ""} {
		if err := store.RenameSessionIfUnchanged(ctx, workspace, r.ID, db.SessionLabel{Text: r.Label}, "replacement"); !errors.Is(err, db.ErrSessionMetadataConflict) {
			t.Fatalf("rename: %v", err)
		}
		if err := store.ToggleSessionPinIfUnchanged(ctx, workspace, r.ID, db.SessionPin{}, time.Now()); !errors.Is(err, db.ErrSessionMetadataConflict) {
			t.Fatalf("pin: %v", err)
		}
		if err := store.DeleteSessionAndClearActiveVersioned(ctx, workspace, r.ID, observed); !errors.Is(err, db.ErrCheckpointConflict) {
			t.Fatalf("clear: %v", err)
		}
	}
	got, err := store.SessionVersion(ctx, r.ID)
	if err != nil || got != observed {
		t.Fatalf("foreign session was changed: %v", err)
	}
}
