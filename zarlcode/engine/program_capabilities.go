package engine

import (
	"context"
	"crypto/sha256"
	"sync/atomic"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/options"
)

// WithProgramForegroundBash enables guarded foreground bash in interactive root
// Build programs. A bash entry orders the entire call_many list; it never grants
// parallel, background or delegated shell execution.
func WithProgramForegroundBash() options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.programForegroundBash = true }
}

// WithDurableProgramResults opts into 15-minute recovery of model-visible
// program emissions. Requires WithToolOutputSink and a pinned session. The
// host must authorize each capture and page, returning the current nonempty
// policy/source revision. A revision change invalidates prior references.
func WithDurableProgramResults(authorize func(context.Context) (string, error)) options.Option[LiveRunner] {
	return func(l *LiveRunner) { l.programResults = &programResults{authorize: authorize} }
}

type programResults struct {
	authorize     func(context.Context) (string, error)
	issued, saved atomic.Uint64
}

// ProgramResultSavings reports committed references and model text bytes
// removed by this runner. No output data or handles enter the counters.
func (l *LiveRunner) ProgramResultSavings() (uint64, uint64) {
	if l.programResults == nil {
		return 0, 0
	}
	return l.programResults.issued.Load(), l.programResults.saved.Load()
}

// programResultSink borrows the turn's existing sink. No second audit write,
// new database or background worker is involved.
type programResultSink struct {
	*ToolOutputSink
	live *LiveRunner
}

var _ runner.ModelOutputSink = programResultSink{}

func (l *LiveRunner) resultScope(ctx context.Context) (db.ResultScope, error) {
	session, _ := ctx.Value(toolOutputSessionKey{}).(string)
	task := taskscope.IDFrom(ctx)
	if session == "" || task == "" || taskscope.DepthFrom(ctx) != 0 || taskscope.WorkModeFrom(ctx).IsValid() || l.isPlan() {
		return db.ResultScope{}, db.ErrNotFound
	}
	version, err := l.programResults.authorize(ctx)
	if err != nil || version == "" {
		return db.ResultScope{}, db.ErrNotFound
	}
	return db.ResultScope{Workspace: l.ws.Root(), SessionID: session, TaskID: string(task), Identity: sha256.Sum256([]byte("program-visible-v1\x00" + version))}, nil
}

func (s programResultSink) RecordModelOutput(ctx context.Context, out runner.ToolOutput, visible string) (string, error) {
	if out.ToolName != program.ToolName.String() || !out.Success || len(out.Parts) != 0 || len(out.Effects) != 0 || len(visible) <= 1024 || len(visible) > 1<<20 {
		return visible, s.Record(ctx, out)
	}
	scope, err := s.live.resultScope(ctx)
	if err != nil || scope.TaskID != out.TaskID {
		return visible, s.Record(ctx, out)
	}
	record, err := outputHistory(out)
	if err != nil {
		return visible, err
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	handle, err := s.Store.CaptureProgramResult(writeCtx, scope, record, visible, time.Now().Add(15*time.Minute))
	if err != nil || handle == "" {
		return visible, err
	}
	preview := resultPreview(visible, handle)
	s.live.programResults.saved.Add(uint64(len(visible)) - uint64(len(preview)))
	s.live.programResults.issued.Add(1)
	return preview, nil
}
