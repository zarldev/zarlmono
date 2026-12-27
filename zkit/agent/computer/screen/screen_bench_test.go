package screen_test

import (
	"context"
	"errors"
	"image"
	"slices"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/computer/control"
	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
	"github.com/zarldev/zarlmono/zkit/agent/computer/screen"
)

func BenchmarkWindowCapture(b *testing.B) {
	conn, id := fixtureWindow(b)
	w := screen.NewWindow(conn, id)
	capture := render.New().Render[screen.CaptureRequest, screen.Frame]
	req := screen.CaptureRequest{}
	b.Run("direct", func(b *testing.B) {
		for b.Loop() {
			if _, err := w.Capture(b.Context(), req); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("render", func(b *testing.B) {
		for b.Loop() {
			if _, err := capture(b.Context(), w.Capture, req); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkFeedback measures sample age on a private display. The policy
// deliberately takes longer than one sampling period. Use a fixed -benchtime
// (for example 200x) to compare distributions independently of calibration.
func BenchmarkFeedback(b *testing.B) {
	conn, id := fixtureWindow(b)
	w := screen.NewWindow(conn, id)
	capture := render.New().Render[screen.CaptureRequest, screen.Frame]
	observe := func(ctx context.Context) (render.Rendered[screen.Frame], error) {
		return capture(ctx, w.Capture, screen.CaptureRequest{})
	}
	var ages []time.Duration
	var stale int
	var lastAck time.Time
	var preInput uint64
	decide := func(ctx context.Context, result render.Rendered[screen.Frame]) (bool, error) {
		// Skip captures already pending when the preceding input was sent.
		if result.CapturedAt.Before(lastAck) {
			preInput++
			return false, nil
		}
		time.Sleep(3 * time.Millisecond) // simulated policy cost; not a synchronization barrier
		receipt, err := w.Click(ctx, result.Capture, image.Pt(4, 3), 50*time.Millisecond)
		switch {
		case errors.Is(err, screen.ErrStaleFrame):
			stale++
		case err != nil:
			return false, err
		default:
			lastAck = receipt.AcknowledgedAt
			ages = append(ages, receipt.AcknowledgedAt.Sub(result.CapturedAt))
			for range 2 {
				event, eventErr := conn.PollForEvent()
				if eventErr != nil || event == nil {
					return false, errors.New("missing paired X11 event")
				}
			}
		}
		return len(ages)+stale == b.N, nil
	}
	b.ResetTimer()
	stats, err := control.Run(b.Context(), time.Millisecond, observe, decide)
	b.StopTimer()
	if err != nil || len(ages) == 0 {
		b.Fatalf("feedback: %+v, %v", stats, err)
	}
	slices.Sort(ages)
	b.ReportMetric(float64(ages[(len(ages)*95-1)/100].Microseconds()), "p95-us/sample-to-ack")
	b.ReportMetric(float64(stats.Captured-stats.Decisions+preInput)/float64(b.N), "skipped/op")
	b.ReportMetric(float64(stale)/float64(b.N), "stale/op")
}
