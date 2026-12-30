package tools

import (
	"context"
	"time"
)

// NestedToolCall describes a child tool invocation performed inside a composite
// tool such as program. Observers receive start before dispatch (including
// rejected attempts). The parent/child/sequence tuple must identify one live
// invocation within the composite, including under concurrent execution.
type NestedToolCall struct {
	ParentID ToolCallID
	ChildID  ToolCallID
	Sequence int
	Call     ToolCall
	Started  time.Time
}

// NestedToolResult describes the terminal state of a child tool invocation
// performed inside a composite tool.
type NestedToolResult struct {
	NestedToolCall
	// Dispatched reports whether the inner executor was invoked. Nil preserves
	// compatibility with observers that do not record dispatch disposition.
	Dispatched *bool
	Result     *ToolResult
	Err        error
	Kind       Kind
	Error      string
	Duration   time.Duration
	// ProgramFailure diagnoses a failure at the composite boundary, not the inner tool.
	ProgramFailure ProgramFailure `json:"-"`
}

// NestedToolObserver observes child tool calls made by composite tools. Methods
// must be non-blocking or quick; they run on the composite tool's execution path.
type NestedToolObserver interface {
	OnNestedToolStarted(context.Context, NestedToolCall)
	OnNestedToolFinished(context.Context, NestedToolResult)
}

// NestedToolCallBinder optionally binds invocation-only host state to a child
// call after its start event has been observed. Unknown or ambiguous calls may
// be returned unchanged.
type NestedToolCallBinder interface {
	BindNestedToolCall(context.Context, NestedToolCall) ToolCall
}

type nestedToolObserverKey struct{}

// ContextWithNestedToolObserver returns a child context carrying obs.
func ContextWithNestedToolObserver(ctx context.Context, obs NestedToolObserver) context.Context {
	if obs == nil {
		return ctx
	}
	return context.WithValue(ctx, nestedToolObserverKey{}, obs)
}

// NestedToolObserverFromContext returns the observer installed on ctx, if any.
func NestedToolObserverFromContext(ctx context.Context) NestedToolObserver {
	obs, _ := ctx.Value(nestedToolObserverKey{}).(NestedToolObserver)
	return obs
}

type toolUsageKey struct{}

// ContextWithToolUsage marks the execution path selected by the host.
func ContextWithToolUsage(ctx context.Context, usage ToolUsage) context.Context {
	return context.WithValue(ctx, toolUsageKey{}, usage)
}

// ToolUsageFromContext returns the host-selected execution path, defaulting to
// direct execution at the outer dispatch boundary.
func ToolUsageFromContext(ctx context.Context) ToolUsage {
	usage, _ := ctx.Value(toolUsageKey{}).(ToolUsage)
	if usage == (ToolUsage{}) {
		return ToolUsages.DIRECT
	}
	return usage
}
