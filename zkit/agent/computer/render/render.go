// Package render coordinates typed observations without prescribing a backend,
// wire representation or action vocabulary.
package render

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/computer"
)

// Payload describes the representation supplied by a capture method.
type Payload interface {
	RenderKind() computer.RenderKind
}

// SourceID identifies one source lifetime. Reconnecting creates a new ID.
type SourceID string

// ObservationID identifies a successful render within a Renderer.
type ObservationID uint64

// Capture preserves the source's sample time and increasing sequence number.
// Sequence orders samples, not state changes. CapturedAt uses the source clock;
// remote adapters must translate clock domains before local age comparisons.
// The producer relinquishes all mutable aliases on return. Readers share the
// value read-only, including any buffers it references.
type Capture[T Payload] struct {
	Value      T
	Source     SourceID
	Sequence   uint64
	CapturedAt time.Time
}

// Rendered adds local timing and identity without re-stamping the sample.
type Rendered[T Payload] struct {
	Capture[T]
	ObservationID ObservationID
	Duration      time.Duration
}

// Renderer assigns observation IDs across concurrent, independently typed
// sources. The zero value is ready for use. Do not copy after first use.
type Renderer struct {
	next atomic.Uint64
}

// New creates a renderer with a new observation ID namespace.
func New() *Renderer { return &Renderer{} }

// Render invokes the backend method directly. Its signature binds the request
// to the result type. A canceled or failed capture never gets an observation ID.
func (r *Renderer) Render[Q any, T Payload](ctx context.Context, capture func(context.Context, Q) (Capture[T], error), request Q) (Rendered[T], error) {
	if err := ctx.Err(); err != nil {
		return Rendered[T]{}, err
	}
	start := time.Now()
	sample, err := capture(ctx, request)
	if err != nil {
		return Rendered[T]{}, fmt.Errorf("capture observation: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Rendered[T]{}, err
	}
	return Rendered[T]{
		Capture:       sample,
		ObservationID: ObservationID(r.next.Add(1)),
		Duration:      time.Since(start),
	}, nil
}
