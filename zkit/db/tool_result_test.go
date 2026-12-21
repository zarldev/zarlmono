package db_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestDurableResultHandle(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	open := func() *db.Store {
		t.Helper()
		store, err := db.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	t.Cleanup(func() {
		if store != nil {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	scope := db.ResultScope{SessionID: "session", TaskID: "task", Workspace: "/work", Identity: [32]byte{1}}
	if err := store.SaveSession(ctx, db.SessionRecord{ID: scope.SessionID, Workspace: scope.Workspace}); err != nil {
		t.Fatal(err)
	}
	r := db.ToolOutputHistory{ToolOutputRecord: db.ToolOutputRecord{ToolCallID: "reused", ToolName: "read", Output: "abc😀def"}, TaskID: scope.TaskID, ExecutionID: "first", Success: true, Dispatched: new(true)}
	expiry := time.Now().Add(time.Hour)
	wrong := scope
	wrong.Workspace = "/other"
	if ref, err := store.CaptureToolResult(ctx, wrong, r, expiry); ref != "" || !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("wrong workspace: %q %v", ref, err)
	}
	first, err := store.CaptureToolResult(ctx, scope, r, expiry)
	if err != nil || first == "" {
		t.Fatalf("issue: %v", err)
	}
	r.Output = "second"
	r.ExecutionID = "second"
	second, err := store.CaptureToolResult(ctx, scope, r, expiry)
	if err != nil || second == first || second == "" {
		t.Fatalf("second issue: %v", err)
	}
	r.Success = false
	if ref, err := store.CaptureToolResult(ctx, scope, r, expiry); err != nil || ref != "" {
		t.Fatalf("failure received reference: %q %v", ref, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = nil
	store = open()
	history, err := store.ListToolOutputHistory(ctx, scope.SessionID)
	if err != nil || len(history) != 3 {
		t.Fatalf("history size %d, %v", len(history), err)
	}
	page, err := store.ReadToolResult(ctx, scope, first, 0, 4)
	if err != nil || page.Content != "abc" || page.NextOffset != 3 || page.TotalBytes != 10 {
		t.Fatalf("first page: %+v %v", page, err)
	}
	page, err = store.ReadToolResult(ctx, scope, first, page.NextOffset, 4)
	if err != nil || page.Content != "😀" {
		t.Fatalf("next page: %+v %v", page, err)
	}
	if _, err := store.ReadToolResult(ctx, scope, first, 4, 4); !errors.Is(err, db.ErrResultRange) {
		t.Fatalf("invalid offset: %v", err)
	}
	for _, field := range []string{"session", "task", "workspace", "identity"} {
		t.Run(field, func(t *testing.T) {
			other := scope
			switch field {
			case "session":
				other.SessionID = "other"
			case "task":
				other.TaskID = "other"
			case "workspace":
				other.Workspace = "/other"
			case "identity":
				other.Identity[0]++
			}
			if _, err := store.ReadToolResult(ctx, other, first, 0, 8); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("wrong scope: %v", err)
			}
			if err := store.RevokeToolResult(ctx, other, first); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("wrong revoke: %v", err)
			}
		})
	}
	if err := store.RevokeToolResult(ctx, scope, first); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadToolResult(ctx, scope, first, 0, 8); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("revoked: %v", err)
	}
	page, err = store.ReadToolResult(ctx, scope, second, 0, 8)
	if err != nil || page.Content != "second" {
		t.Fatalf("second page: %+v %v", page, err)
	}
	if _, err := store.DB().ExecContext(ctx, `UPDATE tool_output_history SET output = 'tampered' WHERE execution_id = 'second'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadToolResult(ctx, scope, second, 0, 8); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("tampered: %v", err)
	}
}
