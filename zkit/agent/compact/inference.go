package compact

import (
	"context"
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Inference attributes one compactor invocation to its configured target.
// Model is the composition root's label for the provider-bound model; an empty
// label is unknown, never the task model. Usage nil means unreported, not zero.
// CompletionTokens already includes any reported reasoning subtotal.
type Inference struct {
	Provider string
	Model    string
	Usage    *llm.Usage
	// Each sidecar retains the latest independently supplied snapshot.
	PricingUsage *llm.PricingUsage
	Execution    *llm.ExecutionObservation
	Duration     time.Duration
}

// Clone detaches the retained observation from the producer's mutable evidence.
func (i Inference) Clone() Inference {
	if i.Usage != nil {
		i.Usage = new(*i.Usage)
	}
	if i.PricingUsage != nil {
		i.PricingUsage = new(i.PricingUsage.Clone())
	}
	if i.Execution != nil {
		i.Execution = new(i.Execution.Clone())
	}
	return i
}

func collectInference(ctx context.Context, provider llm.Provider, model string, req llm.CompletionRequest, engine string, scope inference.Scope) (string, *Inference, error) {
	started := time.Now()
	call := inference.Call{Operation: inference.OperationCompaction, Provider: provider.Name(), Model: model}
	var body string
	var observation *Inference
	var streamErr error
	err := scope.Invoke(ctx, call, provider, req, func(stream llm.CompletionStream) {
		observation = &Inference{Provider: call.Provider, Model: call.Model}
		body, streamErr = collectContent(stream, engine, observation)
		observation.Duration = time.Since(started)
	})
	if err != nil {
		return "", nil, fmt.Errorf("compact.%s: stream: %w", engine, err)
	}
	return body, observation, streamErr
}
