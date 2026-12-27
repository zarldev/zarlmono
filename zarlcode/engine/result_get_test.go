package engine_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestResultGetRequiresCurrentAuthority(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "session.db")
	store, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store == nil {
			return
		}
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	scope := db.ResultScope{Workspace: "/test", SessionID: "session", TaskID: "task", Identity: [32]byte{1}}
	if err := store.SaveSession(ctx, db.SessionRecord{ID: scope.SessionID, Workspace: scope.Workspace}); err != nil {
		t.Fatal(err)
	}
	record := db.ToolOutputHistory{ToolOutputRecord: db.ToolOutputRecord{ToolCallID: "first", ToolName: "read", Output: strings.Repeat("x", 4096) + "tail"}, TaskID: scope.TaskID, ExecutionID: "execution", Success: true, Dispatched: new(true)}
	text, err := engine.CaptureResultContext(ctx, store, scope, record, time.Now().Add(time.Hour))
	if err != nil || len(text) > 512 || strings.Contains(text, "tail") {
		t.Fatalf("preview bytes=%d: %v", len(text), err)
	}
	_, after, ok := strings.Cut(text, `result_get(handle="`)
	if !ok {
		t.Fatal("missing result reference")
	}
	handle, _, ok := strings.Cut(after, `"`)
	if !ok {
		t.Fatal("missing handle terminator")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	authorized := true
	reg := tools.NewRegistry()
	if err := reg.Register(engine.NewResultGetTool(store, func(context.Context) (db.ResultScope, error) {
		if !authorized {
			return db.ResultScope{}, errors.New("CANARY-private")
		}
		return scope, nil
	})); err != nil {
		t.Fatal(err)
	}
	// The source contains no executable original tool, only a gated reader.
	src, err := program.NewSource(engine.NewModeFilteredSource(reg, func() bool { return false }), program.WithExposure(func(spec tools.ToolSpec) tools.Exposure {
		return tools.Exposure{Call: spec.Name == engine.ToolNameResultGet}
	}))
	if err != nil {
		t.Fatal(err)
	}
	run := func(expression string) string {
		t.Helper()
		res, err := src.Execute(ctx, tools.ToolCall{ID: "outer", ToolName: program.ToolName, Arguments: tools.ToolParameters{"script": fmt.Sprintf(`page = result_get(handle=%q, offset=4096, limit=4); emit(%s)`, handle, expression)}})
		if err != nil || !res.Success || len(res.AdmissionReferences) != 0 || len(res.Effects) != 0 {
			t.Fatalf("outer=%+v: %v", res, err)
		}
		return res.Data.(program.Result).String()
	}
	if got := run(`page["data"]["content"]`); got != "tail" {
		t.Fatalf("got %q", got)
	}
	authorized = false
	if got := run(`page`); strings.Contains(got, "CANARY") || strings.Contains(got, "tail") || !strings.Contains(got, `"ok":false`) {
		t.Fatalf("unexpected denial %q", got)
	}
}
