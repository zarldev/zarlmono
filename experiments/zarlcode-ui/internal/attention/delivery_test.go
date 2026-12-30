package attention_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/attention"
)

func TestDeliveryCoalescesAndCloses(t *testing.T) {
	var d attention.Delivery
	defer d.Close()
	now := time.Now()
	errOffline := errors.New("offline")
	d.Send(now, func(context.Context) error { return errOffline })
	unexpected := func(context.Context) error { t.Error("duplicate delivery"); return nil }
	d.Send(now.Add(30*time.Second), unexpected)
	deadline := time.Now().Add(2 * time.Second)
	var result error
	for d.Pending() && time.Now().Before(deadline) {
		result = d.Poll()
		runtime.Gosched()
	}
	if !errors.Is(result, errOffline) || d.Pending() {
		t.Fatalf("pending=%t result=%v", d.Pending(), result)
	}
	d.Send(now.Add(time.Second), unexpected)
	if d.Pending() {
		t.Fatal("burst produced a second notification")
	}
	stopped := make(chan struct{})
	d.Send(now.Add(10*time.Second), func(ctx context.Context) error {
		defer close(stopped)
		<-ctx.Done()
		return ctx.Err()
	})
	d.Close()
	select {
	case <-stopped:
	default:
		t.Fatal("close returned before worker shutdown")
	}
}
