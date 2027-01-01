package cache_test

import (
	"context"
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zkit/cache"
)

func TestMemoryRefresh(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	c := cache.NewMemoryCache[string, int]()
	if err := c.Set(ctx, "old", 1); err != nil {
		t.Fatal(err)
	}
	slow := c.BeginRefresh()
	fast := c.BeginRefresh()
	if got, err := c.Get(ctx, "old"); err != nil || got != 1 {
		t.Fatalf("pre-commit read = %d, %v", got, err)
	}
	values := map[string]int{"new": 2}
	if ok, err := fast.Commit(ctx, values); err != nil || !ok {
		t.Fatalf("commit = %t, %v", ok, err)
	}
	values["new"] = 99
	for _, refresh := range []cache.MemoryRefresh[string, int]{slow, fast} {
		if ok, err := refresh.Commit(ctx, nil); err != nil || ok {
			t.Fatalf("stale commit = %t, %v", ok, err)
		}
	}
	if _, err := c.Get(ctx, "old"); !errors.Is(err, cache.ErrNotFound) {
		t.Fatalf("removed key: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := c.BeginRefresh().Commit(cancelled, nil); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled commit = %t, %v", ok, err)
	}
	if got, err := c.Get(ctx, "new"); err != nil || got != 2 {
		t.Fatalf("snapshot changed = %d, %v", got, err)
	}
}

func TestMemoryRefreshRespectsWrites(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"clear", "delete", "set", "new refresh"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			c := cache.NewMemoryCache[string, int]()
			if err := c.Set(ctx, "key", 1); err != nil {
				t.Fatal(err)
			}
			refresh := c.BeginRefresh()
			var err error
			switch op {
			case "clear":
				err = c.Clear(ctx)
			case "delete":
				_, err = c.Delete(ctx, "key")
			case "set":
				err = c.Set(ctx, "key", 3)
			case "new refresh":
				c.BeginRefresh()
			}
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := refresh.Commit(ctx, map[string]int{"key": 2}); err != nil || ok {
				t.Fatalf("commit after %s = %t, %v", op, ok, err)
			}
		})
	}
}

func TestMemoryCache_Constructor(t *testing.T) {
	tests := []struct {
		name  string
		build func() any
		check func(t *testing.T, c any)
	}{
		{
			name: "string to int",
			build: func() any {
				return cache.NewMemoryCache[string, int]()
			},
			check: func(t *testing.T, c any) {
				mc := c.(*cache.MemoryCache[string, int])
				if mc == nil {
					t.Error("NewMemoryCache() returned nil")
				}
				if got, _ := mc.Len(t.Context()); got != 0 {
					t.Errorf("Len() = %v, want 0", got)
				}
			},
		},
		{
			name: "string to string",
			build: func() any {
				return cache.NewMemoryCache[string, string]()
			},
			check: func(t *testing.T, c any) {
				if c == nil {
					t.Error("NewMemoryCache[string, string]() returned nil")
				}
			},
		},
		{
			name: "int to bool",
			build: func() any {
				return cache.NewMemoryCache[int, bool]()
			},
			check: func(t *testing.T, c any) {
				if c == nil {
					t.Error("NewMemoryCache[int, bool]() returned nil")
				}
			},
		},
		{
			name: "custom struct types",
			build: func() any {
				type customKey struct{ _ int }
				type customValue struct{ _ string }
				return cache.NewMemoryCache[customKey, customValue]()
			},
			check: func(t *testing.T, c any) {
				if c == nil {
					t.Error("NewMemoryCache[customKey, customValue]() returned nil")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.build()
			tt.check(t, c)
		})
	}
}
