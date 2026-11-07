package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func TestRetrievalProviderFailureAndCloseDoNotCreateLocalBackoff(t *testing.T) {
	flights, store, _ := newOperationFlights(t)
	key := "a|lyrics|provider-test"
	provider := &music.ProviderHTTPError{Status: 429, RetryAt: time.Now().Add(time.Minute)}
	lease, err := flights.AcquireOperation(t.Context(), key, operations.Policy{}, false, func(context.Context) error { return provider })
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Wait(t.Context()); !errors.Is(err, provider) {
		t.Fatalf("lost provider error: %v", err)
	}
	lease.Release()
	if _, found, err := store.OperationFailure(t.Context(), key); err != nil || found {
		t.Fatalf("provider error stored as local budget: %v %v", found, err)
	}
	closeKey := "a|track|close-test"
	lease, err = flights.AcquireOperation(t.Context(), closeKey, operations.Policy{Budget: time.Second}, true, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	if err != nil {
		t.Fatal(err)
	}
	lease.Release()
	flights.Close()
	if _, found, err := store.OperationFailure(t.Context(), closeKey); err != nil || found {
		t.Fatalf("close stored as budget: %v %v", found, err)
	}
}
