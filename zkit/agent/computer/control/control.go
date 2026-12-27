// Package control runs typed feedback loops independently of model/tool turns.
package control

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
)

// ErrInterval reports an invalid sampling interval.
var ErrInterval = errors.New("capture interval must be positive")

// Use a distinct successful stop so that the first terminal cause wins even
// when the peer callback returns context.Canceled during teardown.
var errGoalReached = errors.New("feedback goal reached")

// Stats counts completed observations and policy invocations, including any
// pending or superseded samples in Captured but not in Decisions.
type Stats struct {
	Captured  uint64
	Decisions uint64
}

// Run samples immediately and then at the requested interval. A slow policy
// receives the newest available sample, never a queue of obsolete observations.
// Decide runs serially and returns true when the goal is reached. Only samples,
// never actions, are coalesced. The caller supplies a single capture stream;
// both callbacks must honor cancellation. Run joins the sampler before return.
func Run[T render.Payload](ctx context.Context, interval time.Duration,
	capture func(context.Context) (render.Rendered[T], error),
	decide func(context.Context, render.Rendered[T]) (done bool, err error),
) (Stats, error) {
	if interval <= 0 {
		return Stats{}, ErrInterval
	}
	ctx, cancel := context.WithCancelCause(ctx)
	var latest render.Latest[T]
	var stats Stats
	var wg sync.WaitGroup
	// Also stop and join on policy panic or runtime.Goexit. The explicit
	// join below synchronizes the stats read on normal returns.
	defer wg.Wait()
	defer cancel(nil)
	wg.Go(func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for ctx.Err() == nil {
			observation, err := capture(ctx)
			if err != nil {
				cancel(err)
				return
			}
			if err := latest.Publish(observation); err != nil {
				cancel(err)
				return
			}
			stats.Captured++
			select {
			case <-ctx.Done():
			case <-ticker.C:
			}
		}
	})
	var after uint64
	for {
		observation, err := latest.Wait(ctx, after)
		if err != nil {
			break
		}
		after = observation.Sequence
		stats.Decisions++
		done, err := decide(ctx, observation)
		if err != nil {
			cancel(err)
			break
		}
		if done {
			cancel(errGoalReached)
			break
		}
	}
	cancel(nil)
	wg.Wait()
	if errors.Is(context.Cause(ctx), errGoalReached) {
		return stats, nil
	}
	return stats, context.Cause(ctx)
}
