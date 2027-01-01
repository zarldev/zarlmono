package cache

import (
	"context"
	"maps"
	"sync"
)

var (
	_ Reader[string, any]     = (*MemoryCache[string, any])(nil)
	_ Writer[string, any]     = (*MemoryCache[string, any])(nil)
	_ ReadWriter[string, any] = (*MemoryCache[string, any])(nil)
	_ Cache[string, any]      = (*MemoryCache[string, any])(nil)
)

// MemoryCache is a thread-safe generic cache implementation.
// It provides concurrent access to a map with read-write locking for performance.
type MemoryCache[K comparable, V any] struct {
	mu       sync.RWMutex
	data     map[K]V
	revision uint64
}

// NewMemoryCache creates a new thread-safe memory cache with the specified key and value types.
func NewMemoryCache[K comparable, V any]() *MemoryCache[K, V] {
	return &MemoryCache[K, V]{
		data: make(map[K]V),
	}
}

// MemoryRefresh authorizes one conditional replacement of a memory cache.
// Obtain it from [MemoryCache.BeginRefresh] before preparing new entries.
type MemoryRefresh[K comparable, V any] struct {
	owner    *MemoryCache[K, V]
	revision uint64
}

// BeginRefresh supersedes older refreshes without hiding the existing entries.
// Build the next set outside the lock. Abandoning the refresh needs no cleanup.
func (c *MemoryCache[K, V]) BeginRefresh() MemoryRefresh[K, V] {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.revision++
	return MemoryRefresh[K, V]{owner: c, revision: c.revision}
}

// Commit replaces all entries atomically, taking a shallow copy of entries.
// A newer refresh, a write or a prior commit invalidates this refresh and
// returns (false, nil). Cancellation leaves the existing entries intact.
func (r MemoryRefresh[K, V]) Commit(ctx context.Context, entries map[K]V) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	next := make(map[K]V, len(entries))
	maps.Copy(next, entries)
	c := r.owner
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if c.revision != r.revision {
		return false, nil
	}
	c.data = next
	c.revision++
	return true, nil
}

// Set stores a key-value pair in the cache.
// If the key already exists, its value is updated.
func (c *MemoryCache[K, V]) Set(ctx context.Context, key K, value V) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.revision++
	c.data[key] = value
	return nil
}

// Get retrieves the value associated with the given key.
// Returns ErrNotFound if the key does not exist.
func (c *MemoryCache[K, V]) Get(ctx context.Context, key K) (V, error) {
	select {
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	default:
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	value, exists := c.data[key]
	if !exists {
		var zero V
		return zero, ErrNotFound
	}
	return value, nil
}

// Delete removes a key-value pair from the cache.
// Returns true if the key existed and was deleted, false otherwise.
func (c *MemoryCache[K, V]) Delete(ctx context.Context, key K) (bool, error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	default:
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.revision++
	_, exists := c.data[key]
	if exists {
		delete(c.data, key)
	}
	return exists, nil
}

// Len returns the number of entries in the cache.
func (c *MemoryCache[K, V]) Len(ctx context.Context) (int, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	default:
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.data), nil
}

// Clear removes all entries from the cache.
func (c *MemoryCache[K, V]) Clear(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.revision++
	c.data = make(map[K]V)
	return nil
}

// Healthy returns ctx.Err() when canceled; otherwise memory cache is healthy.
func (c *MemoryCache[K, V]) Healthy(ctx context.Context) error {
	return ctx.Err()
}
