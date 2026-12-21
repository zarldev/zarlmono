package db_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/db"
)

func TestProgramProjectionNeverDeliversAuditEnvelope(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	scope := db.ResultScope{Workspace: "/test", SessionID: "session", TaskID: "task", Identity: [32]byte{1}}
	if err := store.SaveSession(ctx, db.SessionRecord{ID: scope.SessionID, Workspace: scope.Workspace}); err != nil {
		t.Fatal(err)
	}
	const raw = `{"output":"first\nsecond","stats":{"private":"CANARY"}}`
	record := db.ToolOutputHistory{ToolOutputRecord: db.ToolOutputRecord{ToolCallID: "p", ToolName: "program", Output: raw}, ExecutionID: "run", TaskID: scope.TaskID, Success: true, Dispatched: new(true)}
	for _, tc := range []struct {
		name, visible string
		expiry        time.Duration
		want          bool
	}{
		{"redacted", "first", time.Hour, false},
		{"expired", "first\nsecond", -time.Hour, false},
		{"exact", "first\nsecond", time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record.ExecutionID = tc.name
			h, err := store.CaptureProgramResult(ctx, scope, record, tc.visible, time.Now().Add(tc.expiry))
			if err != nil || (h != "") != tc.want {
				t.Fatalf("issued=%t err=%v", h != "", err)
			}
			if !tc.want {
				return
			}
			page, err := store.ReadToolResult(ctx, scope, h, 0, 512)
			if err != nil || page.Content != tc.visible || page.TotalBytes != len(tc.visible) {
				t.Fatalf("projection size=%d err=%v", page.TotalBytes, err)
			}
			if _, err := store.ReadToolResult(ctx, scope, "tr1_"+h[4:], 0, 512); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("retyped handle: %v", err)
			}
		})
	}
	rows, err := store.ListToolOutputHistory(ctx, scope.SessionID)
	if err != nil || len(rows) != 3 {
		t.Fatalf("history=%d err=%v", len(rows), err)
	}
	for _, row := range rows {
		if row.Output != raw {
			t.Fatal("audit data changed")
		}
	}
}
