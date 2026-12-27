package db

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zkit/db/gen"
)

// ResultScope must be derived from the authorized caller, never model arguments.
// Identity binds the current tool schema, source and authority versions.
type ResultScope struct {
	Workspace, SessionID, TaskID string
	Identity                     [32]byte
}

// ResultPage is a bounded UTF-8 fragment, not a new execution or admission.
type ResultPage struct {
	Content                string
	NextOffset, TotalBytes int
}

// ErrResultRange indicates an invalid byte offset or page size.
var ErrResultRange = errors.New("invalid result range")

func (s ResultScope) digest(handle, executionID, callID, name, output string, expiry int64) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "result-v1:%x:%d:", s.Identity, expiry)
	for _, field := range []string{handle, s.Workspace, s.SessionID, s.TaskID, executionID, callID, name, output} {
		fmt.Fprintf(h, "%d:%s", len(field), field)
	}
	return h.Sum(nil)
}

// CaptureToolResult records the same immutable history and latest projection as
// CaptureToolOutput. Only successful dispatched text captures up to 1 MiB with
// a complete scope receive a handle. Empty handle means history only.
func (s *Store) CaptureToolResult(ctx context.Context, scope ResultScope, r ToolOutputHistory, expires time.Time) (string, error) {
	return s.captureResult(ctx, scope, r, expires, "tr1_")
}

// CaptureProgramResult stores the original audit envelope but makes only its
// emitted output addressable. A truncated, redacted or otherwise different
// model message cannot authorize the unfiltered payload.
func (s *Store) CaptureProgramResult(ctx context.Context, scope ResultScope, r ToolOutputHistory, visible string, expires time.Time) (string, error) {
	if r.ToolName != "program" || len(r.Output) > 1<<20 || visible == "" || programText(r.Output) != visible {
		return "", s.CaptureToolOutput(ctx, scope.SessionID, r)
	}
	return s.captureResult(ctx, scope, r, expires, "tp1_")
}

func programText(raw string) string {
	var envelope struct {
		Output json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil || len(envelope.Output) == 0 {
		return ""
	}
	if envelope.Output[0] != '"' {
		return string(envelope.Output)
	}
	var text string
	if err := json.Unmarshal(envelope.Output, &text); err != nil {
		return ""
	}
	return text
}

func (s *Store) captureResult(ctx context.Context, scope ResultScope, r ToolOutputHistory, expires time.Time, prefix string) (string, error) {
	if scope.Workspace == "" || scope.SessionID == "" || scope.TaskID == "" || scope.TaskID != r.TaskID || r.SessionID != "" && r.SessionID != scope.SessionID {
		return "", ErrNotFound
	}
	if scope.Identity == ([32]byte{}) || !r.Success || r.Error != "" || r.Dispatched == nil || !*r.Dispatched || r.ExecutionID == "" || r.ToolName == "" || r.ToolCallID == "" || len(r.Output) > 1<<20 || !utf8.ValidString(r.Output) || !expires.After(time.Now()) {
		return "", s.CaptureToolOutput(ctx, scope.SessionID, r)
	}
	handle := prefix + rand.Text()
	expiry := expires.UnixNano()
	ref := gen.AttachToolResultHandleParams{Handle: handle, Workspace: scope.Workspace, SessionID: scope.SessionID, TaskID: scope.TaskID, Identity: scope.Identity[:], ExpiresAt: expiry, Digest: scope.digest(handle, r.ExecutionID, r.ToolCallID, r.ToolName, r.Output, expiry)}
	if err := s.captureToolOutput(ctx, scope.SessionID, r, &ref); err != nil {
		return "", err
	}
	return handle, nil
}

// ReadToolResult verifies a committed capture without dispatching any tool. A
// missing, damaged, revoked, expired or out-of-scope reference returns ErrNotFound.
func (s *Store) ReadToolResult(ctx context.Context, scope ResultScope, handle string, offset, limit int) (ResultPage, error) {
	if offset < 0 || limit < utf8.UTFMax || limit > 16<<10 {
		return ResultPage{}, ErrResultRange
	}
	project := strings.HasPrefix(handle, "tp1_")
	if len(handle) > 100 || (!project && !strings.HasPrefix(handle, "tr1_")) {
		return ResultPage{}, ErrNotFound
	}
	row, err := s.read.ReadToolResultHandle(ctx, gen.ReadToolResultHandleParams{Handle: handle, Workspace: scope.Workspace, SessionID: scope.SessionID, TaskID: scope.TaskID, Identity: scope.Identity[:], ExpiresAt: time.Now().UnixNano()})
	if errors.Is(err, sql.ErrNoRows) {
		return ResultPage{}, ErrNotFound
	}
	if err != nil {
		return ResultPage{}, fmt.Errorf("read tool result: %w", err)
	}
	if !bytes.Equal(row.Digest, scope.digest(handle, row.ExecutionID, row.ToolCallID, row.ToolName, row.Output, row.ExpiresAt)) || !utf8.ValidString(row.Output) {
		return ResultPage{}, ErrNotFound
	}
	if project {
		row.Output = programText(row.Output)
		if row.Output == "" {
			return ResultPage{}, ErrNotFound
		}
	}
	size := len(row.Output)
	if offset > size || offset < size && !utf8.RuneStart(row.Output[offset]) {
		return ResultPage{}, ErrResultRange
	}
	end := min(size, offset+limit)
	for end < size && !utf8.RuneStart(row.Output[end]) {
		end--
	}
	return ResultPage{Content: strings.Clone(row.Output[offset:end]), NextOffset: end, TotalBytes: size}, nil
}

// RevokeToolResult removes access to one capture without deleting its history.
func (s *Store) RevokeToolResult(ctx context.Context, scope ResultScope, handle string) error {
	count, err := s.q.RevokeToolResultHandle(ctx, gen.RevokeToolResultHandleParams{Handle: handle, Workspace: scope.Workspace, SessionID: scope.SessionID, TaskID: scope.TaskID, Identity: scope.Identity[:]})
	if err != nil {
		return fmt.Errorf("revoke tool result: %w", err)
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}
