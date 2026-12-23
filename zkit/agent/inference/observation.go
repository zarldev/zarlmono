package inference

import (
	"context"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Observation is owned evidence for one admitted invocation, independent of
// accounting. Operation, Provider and Model are host-selected labels. Usage and
// sidecars are independently optional latest snapshots, never merged or summed.
// Nil means absent, distinct from present unknown or known zero. Outcome describes
// stream consumption, not semantic response validity. No response text is retained.
// A value copy borrows pointers; Clone returns an independent snapshot.
type Observation struct {
	Operation    Operation
	Provider     string
	Model        string
	Member       string
	ParentID     taskscope.ID
	RootID       taskscope.ID
	TaskID       taskscope.ID
	Depth        int
	Usage        *llm.Usage
	PricingUsage *llm.PricingUsage
	Execution    *llm.ExecutionObservation
	Duration     time.Duration
	Outcome      StreamOutcome
}

// Clone returns an observation with independent usage and sidecar storage.
func (o Observation) Clone() Observation {
	if o.Usage != nil {
		usage := *o.Usage
		o.Usage = &usage
	}
	if o.PricingUsage != nil {
		usage := o.PricingUsage.Clone()
		o.PricingUsage = &usage
	}
	if o.Execution != nil {
		execution := o.Execution.Clone()
		o.Execution = &execution
	}
	return o
}

// InvokeObserved admits and consumes one invocation through the same accounting
// path as Invoke. Only admission errors are returned. Observed usage and sidecars
// are cloned during yield before accounting and downstream callbacks. Chunks and
// the downstream boolean are forwarded unchanged.
// observed receives one owned snapshot synchronously after accounting settlement,
// outside its locks, including on panic unwind (without recovering the panic).
// Refused admission invokes neither source nor observed. consume must synchronously
// consume or stop the one-shot stream. Duration ends before settlement callbacks
// and excludes semantic parsing. Callbacks must tolerate concurrent invocations
// and must not retain ctx. The zero Scope still observes without accounting.
// Interrupted consumption takes precedence over an observed error, then consumer
// stop, then normal EOF. An observed error is cancelled when it has a context
// cancellation identity or matches the context cause at yield; otherwise it is
// failed. Later cleanup cancellation never reinterprets normal EOF or an error.
func (s Scope) InvokeObserved(ctx context.Context, call Call, source client, req llm.CompletionRequest, consume func(llm.CompletionStream), observed func(context.Context, Observation)) error {
	var record Observation
	if call.ParentID == "" {
		call.ParentID = taskscope.ParentIDFrom(ctx)
	}
	if call.RootID == "" {
		call.RootID = taskscope.RootIDFrom(ctx)
		if call.RootID == "" {
			call.RootID = taskscope.IDFrom(ctx)
		}
	}
	present := false
	defer func() {
		if present {
			observed(ctx, record)
		}
	}()
	return s.invoke(ctx, call, func(account func(llm.CompletionStream) llm.CompletionStream) {
		present = true
		record = Observation{Operation: call.Operation, Provider: call.Provider, Model: call.Model, Member: s.Member, ParentID: call.ParentID, RootID: call.RootID, TaskID: taskscope.IDFrom(ctx), Depth: taskscope.DepthFrom(ctx)}
		started := time.Now()
		record.Outcome = StreamOutcomes.INTERRUPTED
		finished := false
		finish := func() {
			if !finished {
				record.Duration = time.Since(started)
				finished = true
			}
		}
		// Construction panic or an unconsumed stream must still finish before settlement.
		defer finish()
		stream := source.Complete(ctx, req)
		consume(account(func(yield func(llm.CompletionChunk, error) bool) {
			defer finish()
			outcome := StreamOutcomes.COMPLETED
			stream(func(chunk llm.CompletionChunk, err error) bool {
				record.capture(chunk)
				if err != nil {
					outcome = streamFailure(ctx, err)
				}
				keep := yield(chunk, err)
				if !keep && outcome == StreamOutcomes.COMPLETED {
					outcome = StreamOutcomes.STOPPED
				}
				return keep
			})
			record.Outcome = outcome
		}))
	})
}

func (o *Observation) capture(chunk llm.CompletionChunk) {
	if chunk.UsageReported {
		o.Usage = new(chunk.Usage)
	}
	if chunk.PricingUsage != nil {
		o.PricingUsage = new(chunk.PricingUsage.Clone())
	}
	if chunk.Execution != nil {
		o.Execution = new(chunk.Execution.Clone())
	}
}

func streamFailure(ctx context.Context, err error) StreamOutcome {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Cause(ctx)) {
		return StreamOutcomes.CANCELLED
	}
	return StreamOutcomes.FAILED
}

// ResponseObservation pairs transport evidence with post-stream semantic validity.
// It is used by application-owned auxiliary helpers, not main provider attempts.
// Value copies borrow sidecars; Clone returns an independently owned snapshot.
type ResponseObservation struct {
	Inference Observation
	Valid     bool
}

// Clone returns independently owned transport evidence.
func (o ResponseObservation) Clone() ResponseObservation {
	o.Inference = o.Inference.Clone()
	return o
}
