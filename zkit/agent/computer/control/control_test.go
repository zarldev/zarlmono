package control_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/computer/browser"
	"github.com/zarldev/zarlmono/zkit/agent/computer/control"
	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
)

type observation = render.Rendered[browser.SemanticObservation]

func TestRunSkipsObsoleteFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var seq uint64
		capture := func(context.Context) (observation, error) {
			seq++
			var frame observation
			frame.Source = "test"
			frame.Sequence = seq
			frame.CapturedAt = time.Now()
			return frame, nil
		}
		var previous uint64
		stats, err := control.Run(t.Context(), 10*time.Millisecond, capture, func(_ context.Context, frame observation) (bool, error) {
			if previous == 0 {
				previous = frame.Sequence
				time.Sleep(55 * time.Millisecond)
				return false, nil
			}
			if previous != 1 || frame.Sequence != 6 || time.Since(frame.CapturedAt) != 5*time.Millisecond {
				t.Errorf("sequences %d -> %d, age %v", previous, frame.Sequence, time.Since(frame.CapturedAt))
			}
			return true, nil
		})
		if err != nil || stats != (control.Stats{Captured: 6, Decisions: 2}) {
			t.Fatalf("slow consumer: %+v, %v", stats, err)
		}
	})
}

func TestRunFirstFailureCancelsPeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lost := errors.New("display disconnected")
		started := false
		capture := func(context.Context) (observation, error) {
			if started {
				return observation{}, lost
			}
			started = true
			var frame observation
			frame.Sequence = 1
			return frame, nil
		}
		stats, err := control.Run(t.Context(), time.Second, capture, func(ctx context.Context, _ observation) (bool, error) {
			<-ctx.Done()
			return false, ctx.Err()
		})
		if !errors.Is(err, lost) || stats.Decisions != 1 {
			t.Fatalf("capture failure: %+v, %v", stats, err)
		}
	})
}

func TestRunJoinsBlockedCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stopped := false
		capture := func(ctx context.Context) (observation, error) {
			<-ctx.Done()
			stopped = true
			return observation{}, ctx.Err()
		}
		timer := time.AfterFunc(time.Second, cancel)
		defer timer.Stop()
		stats, err := control.Run(ctx, time.Second, capture, func(context.Context, observation) (bool, error) {
			t.Fatal("unexpected decision")
			return true, nil
		})
		if !errors.Is(err, context.Canceled) || !stopped || stats != (control.Stats{}) {
			t.Fatalf("shutdown: %+v, %v, stopped=%v", stats, err, stopped)
		}
	})
}

func TestRunPolicyPanicJoinsSampler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		stopped := make(chan struct{})
		var seq uint64
		capture := func(ctx context.Context) (observation, error) {
			seq++
			if seq == 1 {
				var first observation
				first.Sequence = seq
				return first, nil
			}
			close(started)
			<-ctx.Done()
			close(stopped)
			return observation{}, ctx.Err()
		}
		const failure = "policy panic"
		defer func() {
			if got := recover(); got != failure {
				t.Fatalf("recovered %v, want policy panic", got)
			}
			select {
			case <-stopped:
			default:
				t.Error("sampler not joined before panic propagated")
			}
		}()
		_, _ = control.Run(t.Context(), time.Second, capture, func(context.Context, observation) (bool, error) {
			<-started
			panic(failure)
		})
	})
}
