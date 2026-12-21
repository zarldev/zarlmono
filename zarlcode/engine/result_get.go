package engine

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/db"
)

// ToolNameResultGet identifies the opt-in, guarded capture reader.
const ToolNameResultGet tools.ToolName = "result_get"

// ResultGetArgs selects a page, never a session, workspace, task or policy.
type ResultGetArgs struct {
	Handle string `json:"handle" doc:"Opaque result reference, not a tool call ID."`
	Offset int    `json:"offset,omitempty" doc:"Start at this UTF-8 byte boundary; default 0."`
	Limit  int    `json:"limit,omitempty" doc:"Page size in bytes (4–16384); default 8192."`
}

type resultFragment struct {
	Content    string `json:"content"`
	NextOffset int    `json:"next_offset"`
	TotalBytes int    `json:"total_bytes"`
	Done       bool   `json:"done"`
}

// NewResultGetTool borrows the store and authorizes each read in the current
// execution context. Hosts must register this through the guarded source only
// for scopes whose stored output is suitable for delivery to the caller.
func NewResultGetTool(store *db.Store, authorize func(context.Context) (db.ResultScope, error)) tools.Tool {
	return tools.New(tools.ToolSpec{Manifest: tools.ReceiptManifest(true), Name: ToolNameResultGet, Description: "Read a bounded page of a captured result without executing the original tool. Follow next_offset until done.", Parameters: tools.SchemaFor[ResultGetArgs]()}, func(ctx context.Context, args ResultGetArgs) (resultFragment, error) {
		scope, err := authorize(ctx)
		if err != nil {
			return resultFragment{}, tools.Permission("result_get", "result unavailable")
		}
		if args.Limit == 0 {
			args.Limit = 8192
		}
		page, err := store.ReadToolResult(ctx, scope, args.Handle, args.Offset, args.Limit)
		if errors.Is(err, db.ErrResultRange) {
			return resultFragment{}, tools.Validation("result_get", "invalid page range")
		}
		if err != nil {
			return resultFragment{}, tools.NotFound("result_get", "result unavailable")
		}
		return resultFragment{Content: page.Content, NextOffset: page.NextOffset, TotalBytes: page.TotalBytes, Done: page.NextOffset == page.TotalBytes}, nil
	})
}

// CaptureResultContext returns compact text only after the scoped capture has
// committed. The host must pass model-safe text, not privileged raw diagnostics.
// The caller keeps the original message IDs, evidence and structured effects.
func CaptureResultContext(ctx context.Context, store *db.Store, scope db.ResultScope, record db.ToolOutputHistory, expires time.Time) (string, error) {
	handle, err := store.CaptureToolResult(ctx, scope, record, expires)
	if err != nil {
		return record.Output, fmt.Errorf("capture result context: %w", err)
	}
	if handle == "" || len(record.Output) <= 1024 {
		return record.Output, nil
	}
	return resultPreview(record.Output, handle), nil
}

func resultPreview(text, handle string) string {
	end := 256
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return fmt.Sprintf("%s\n[success; %d bytes]\nRead with result_get(handle=%q, offset=0). Do not rerun.", text[:end], len(text), handle)
}
