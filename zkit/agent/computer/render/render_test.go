package render_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/computer"
	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
)

type pixels []byte

func (pixels) RenderKind() computer.RenderKind { return computer.RenderKinds.FRAME }

func sample(_ context.Context, seq uint64) (render.Capture[pixels], error) {
	return render.Capture[pixels]{Value: pixels{42}, Source: "display", Sequence: seq, CapturedAt: time.Now()}, nil
}

func TestRenderPreservesCaptureTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := render.New()
		capture := r.Render[uint64, pixels]
		at := time.Now()
		result, err := capture(t.Context(), func(ctx context.Context, seq uint64) (render.Capture[pixels], error) {
			frame, err := sample(ctx, seq)
			time.Sleep(12 * time.Millisecond)
			return frame, err
		}, 9)
		if err != nil {
			t.Fatal(err)
		}
		if !result.CapturedAt.Equal(at) || result.Duration != 12*time.Millisecond || result.Source != "display" || result.Sequence != 9 || result.ObservationID != 1 || result.Value[0] != 42 {
			t.Fatalf("unexpected render provenance: %+v", result)
		}
	})
}

func TestRenderFailureAndCancellation(t *testing.T) {
	r := render.New()
	capture := r.Render[uint64, pixels]
	missing := errors.New("lost display")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := capture(ctx, func(context.Context, uint64) (render.Capture[pixels], error) {
		return render.Capture[pixels]{}, missing
	}, 1); !errors.Is(err, missing) {
		t.Fatalf("source failure: %v", err)
	}
	if _, err := capture(ctx, func(ctx context.Context, seq uint64) (render.Capture[pixels], error) {
		cancel()
		return sample(ctx, seq)
	}, 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-capture cancellation: %v", err)
	}
	if _, err := capture(ctx, func(context.Context, uint64) (render.Capture[pixels], error) {
		t.Fatal("capture after cancellation")
		return render.Capture[pixels]{}, nil
	}, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled: %v", err)
	}
	first, err := capture(t.Context(), sample, 4)
	if err != nil || first.ObservationID != 1 {
		t.Fatalf("first success: %+v, %v", first, err)
	}
}

func TestLatestRetainsNewestFromOneSource(t *testing.T) {
	var slot render.Latest[pixels]
	if _, ok := slot.Load(); ok {
		t.Fatal("slot starts populated")
	}
	capture := render.New().Render[uint64, pixels]
	first, err := capture(t.Context(), sample, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := slot.Publish(first); err != nil {
		t.Fatal(err)
	}
	held, ok := slot.Load()
	if !ok {
		t.Fatal("first capture missing")
	}
	newest, err := capture(t.Context(), sample, 3)
	if err != nil {
		t.Fatal(err)
	}
	newest.Value = pixels{17}
	if err := slot.Publish(newest); err != nil {
		t.Fatal(err)
	}
	if err := slot.Publish(first); !errors.Is(err, render.ErrOutOfOrder) {
		t.Fatalf("late capture: %v", err)
	}
	foreign := newest
	foreign.Source = "reconnected"
	foreign.Sequence++
	if err := slot.Publish(foreign); !errors.Is(err, render.ErrSourceChanged) {
		t.Fatalf("reconnect: %v", err)
	}
	got, err := slot.Wait(t.Context(), held.Sequence)
	if err != nil || got.Sequence != 3 || got.Value[0] != 17 || held.Value[0] != 42 {
		t.Fatalf("held=%+v current=%+v err=%v", held, got, err)
	}
}

func TestConcurrentRenderAndWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slot render.Latest[pixels]
		capture := render.New().Render[uint64, pixels]
		var wg sync.WaitGroup
		const readers = 8
		ids := make(chan render.ObservationID, readers)
		for range readers {
			wg.Go(func() {
				got, err := slot.Wait(t.Context(), 0)
				if err != nil || got.Sequence != 1 {
					t.Errorf("wait: %+v, %v", got, err)
					return
				}
				next, err := capture(t.Context(), sample, 2)
				if err != nil {
					t.Error(err)
					return
				}
				ids <- next.ObservationID
			})
		}
		synctest.Wait()
		frame, err := capture(t.Context(), sample, 1)
		if err != nil {
			t.Fatal(err)
		}
		if err := slot.Publish(frame); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		close(ids)
		seen := map[render.ObservationID]bool{frame.ObservationID: true}
		for id := range ids {
			seen[id] = true
		}
		if len(seen) != readers+1 {
			t.Fatalf("observation IDs: %v", seen)
		}
	})
}
