package modelsdev_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/modelsdev"
	"github.com/zarldev/zarlmono/zkit/cache"
)

// Hold the first cache read so a caller waiting for the refresh lock would
// deadlock in the test bubble instead of falling back to static metadata.
type gatedCache struct {
	cache.Cache[string, modelsdev.Snapshot]
	ready <-chan struct{}
}

func (c gatedCache) Get(ctx context.Context, key string) (modelsdev.Snapshot, error) {
	select {
	case <-ctx.Done():
		return modelsdev.Snapshot{}, ctx.Err()
	case <-c.ready:
		return c.Cache.Get(ctx, key)
	}
}

func TestSourceNonblockingRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		ready := make(chan struct{})
		store := gatedCache{cache.NewMemoryCache[string, modelsdev.Snapshot](), ready}
		snapshot := modelsdev.Snapshot{
			Schema: 4, FetchedAt: time.Now(), Revision: "test",
			Entries: map[string]map[string]modelsdev.Entry{"openai": {"gpt-test": {
				Evidence: modelsdev.Evidence{Limits: llm.ModelLimits{ContextTokens: 128_000}},
			}}},
		}
		if err := store.Set(ctx, "models.dev", snapshot); err != nil {
			t.Fatal(err)
		}
		refresh := make(chan struct{}, 1)
		source := modelsdev.New(store, modelsdev.WithRefreshSignal(refresh), modelsdev.WithTTL(time.Minute))
		done := make(chan error, 1)
		go func() { done <- source.Warm(ctx) }()
		synctest.Wait()
		check := func(want bool) {
			t.Helper()
			_, exact := source.Lookup(ctx, "openai", "gpt-test")
			_, intrinsic := source.LookupIntrinsic(ctx, "gpt-test")
			_, evidence := source.LookupEvidence(ctx, "openai", "gpt-test")
			if exact != want || intrinsic != want || evidence != want {
				t.Errorf("exact=%t intrinsic=%t evidence=%t, want all %t", exact, intrinsic, evidence, want)
			}
		}
		check(false)
		close(ready)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		<-refresh
		check(true)
		if len(refresh) != 0 {
			t.Fatal("fresh metadata requested a refresh")
		}
		time.Sleep(2 * time.Minute)
		check(true)
		if len(refresh) != 1 {
			t.Fatal("stale metadata did not request a refresh")
		}
	})
}

type countingSnapshotCache struct {
	inner cache.Cache[string, modelsdev.Snapshot]
	gets  atomic.Int64
}

func TestSourceStaleSnapshotBacksOffAfterRefreshFailure(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	store := cache.NewMemoryCache[string, modelsdev.Snapshot]()
	stale := modelsdev.Snapshot{
		Schema: 4, FetchedAt: time.Now().Add(-time.Hour),
		Entries: map[string]map[string]modelsdev.Entry{"openai": {"gpt-test": {}}},
	}
	if err := store.Set(t.Context(), "models.dev", stale); err != nil {
		t.Fatal(err)
	}
	source := modelsdev.New(store, modelsdev.WithTTL(time.Minute), modelsdev.WithBaseURL(server.URL))
	for range 5 {
		if _, ok := source.Lookup(t.Context(), "openai", "gpt-test"); !ok {
			t.Fatal("stale snapshot was not served")
		}
	}
	// The shared HTTP client retries one refresh three times. The important
	// invariant is that the following four lookups do not start new refreshes.
	if got := requests.Load(); got != 3 {
		t.Fatalf("refresh requests = %d, want one three-attempt refresh during backoff", got)
	}
}

func TestSourceColdFailureBacksOff(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "unavailable", http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	store := cache.NewMemoryCache[string, modelsdev.Snapshot]()
	source := modelsdev.New(store, modelsdev.WithBaseURL(server.URL))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := source.Warm(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled warm: got %v, want context.Canceled", err)
	}
	if err := source.Warm(t.Context()); err == nil || requests.Load() != 1 {
		t.Fatalf("warm after cancellation: err=%v, requests=%d, want one unsuccessful fetch", err, requests.Load())
	}
	if _, ok := source.Lookup(t.Context(), "openai", "gpt-test"); ok {
		t.Fatal("lookup found a model without a snapshot")
	}
	if _, ok := source.LookupIntrinsic(t.Context(), "gpt-test"); ok {
		t.Fatal("intrinsic lookup found a model without a snapshot")
	}
	if err := source.Warm(t.Context()); err == nil {
		t.Fatal("warm reported success during cold backoff")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want one fetch during cold backoff", got)
	}
}

func TestSourceColdFailureRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := cache.NewMemoryCache[string, modelsdev.Snapshot]()
		// Fail request construction without real network I/O in the time bubble.
		source := modelsdev.New(store, modelsdev.WithBaseURL("://"))
		if err := source.Warm(t.Context()); err == nil {
			t.Fatal("invalid endpoint accepted")
		}
		snapshot := modelsdev.Snapshot{
			Schema: 4, FetchedAt: time.Now(),
			Entries: map[string]map[string]modelsdev.Entry{"openai": {"gpt-test": {}}},
		}
		if err := store.Set(t.Context(), "models.dev", snapshot); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if _, ok := source.Lookup(t.Context(), "openai", "gpt-test"); !ok {
			t.Fatal("did not recover from cold failure after backoff")
		}
	})
}

func (c *countingSnapshotCache) Get(ctx context.Context, key string) (modelsdev.Snapshot, error) {
	c.gets.Add(1)
	return c.inner.Get(ctx, key)
}

func (c *countingSnapshotCache) Set(ctx context.Context, key string, value modelsdev.Snapshot) error {
	return c.inner.Set(ctx, key, value)
}

func (c *countingSnapshotCache) Delete(ctx context.Context, key string) (bool, error) {
	return c.inner.Delete(ctx, key)
}

func (c *countingSnapshotCache) Clear(ctx context.Context) error { return c.inner.Clear(ctx) }

func (c *countingSnapshotCache) Len(ctx context.Context) (int, error) {
	return c.inner.Len(ctx)
}

func (c *countingSnapshotCache) Healthy(ctx context.Context) error {
	return c.inner.Healthy(ctx)
}

// Repeated metadata resolution drives every visible Ctrl+E model-picker row.
// Once Source has loaded a fresh snapshot, those lookups must stay in memory
// rather than rereading and unmarshalling the whole persistent cache per field.
func TestSourceLookupCachesSnapshotInMemory(t *testing.T) {
	store := &countingSnapshotCache{inner: cache.NewMemoryCache[string, modelsdev.Snapshot]()}
	snapshot := modelsdev.Snapshot{
		Schema:    4,
		FetchedAt: time.Now(),
		Entries: map[string]map[string]modelsdev.Entry{
			"openai": {
				"gpt-test": {Evidence: modelsdev.Evidence{Limits: llm.ModelLimits{ContextTokens: 128_000}, Tools: llm.Supports.SUPPORTSUPPORTED}},
			},
		},
	}
	if err := store.Set(t.Context(), "models.dev", snapshot); err != nil {
		t.Fatalf("seed snapshot: %v", err)
	}
	source := modelsdev.New(store)

	for range 20 {
		if _, ok := source.Lookup(t.Context(), "openai", "gpt-test"); !ok {
			t.Fatal("provider lookup missed seeded model")
		}
		if _, ok := source.LookupIntrinsic(t.Context(), "gpt-test"); !ok {
			t.Fatal("intrinsic lookup missed seeded model")
		}
	}
	if got := store.gets.Load(); got != 1 {
		t.Fatalf("persistent cache reads = %d, want 1", got)
	}
}
