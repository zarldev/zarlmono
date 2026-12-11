package assets_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func negativeAssetPath(dir, id string) string {
	return filepath.Join(dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id))))
}

func TestNegativeTimestampAbsoluteExpiryAndLocalDisk(t *testing.T) {
	var calls atomic.Int32
	rt := transportFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: ioNopCloser{bytes.NewReader(nil)}, Header: make(http.Header)}, nil
	})
	dir := t.TempDir()
	const ttl = 100 * time.Millisecond
	s, err := assets.NewWithConfig(t.Context(), dir, music.ArtworkPolicy{}, rt, assets.Config{NetworkQuietPeriod: -1, FailureTTL: ttl})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	id := "https://i.scdn.co/image/negative-timestamp"
	var first time.Time
	for i := range 3 {
		art, layer, at, err := s.Get(t.Context(), id, false)
		if err == nil || len(art.PNG) != 0 || (i > 0 && layer != music.Memory) {
			t.Fatalf("attempt %d: layer=%s err=%v pixels=%d", i, layer, err, len(art.PNG))
		}
		if i == 0 {
			first = at
		} else if !at.Equal(first) {
			t.Fatalf("negative timestamp refreshed on lookup: first=%v got=%v", first, at)
		}
	}
	if first.IsZero() || calls.Load() != 1 {
		t.Fatalf("negative timestamp or duplicate HTTP: at=%v calls=%d", first, calls.Load())
	}
	if wait := time.Until(first.Add(ttl)); wait > 0 {
		select {
		case <-time.After(wait):
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	if _, layer, at, err := s.Get(t.Context(), id, false); err == nil || layer == music.Memory || !at.After(first) || calls.Load() != 2 {
		t.Fatalf("expired negative not refetched: layer=%s at=%v err=%v calls=%d", layer, at, err, calls.Load())
	}

	// A separate writer can populate disk even while the HTTP failure is cached.
	data := fixturePNG(t)
	path := negativeAssetPath(dir, id)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	art, layer, _, err := s.Get(t.Context(), id, true)
	if err != nil || layer != music.Local || !bytes.Equal(art.PNG, data) || calls.Load() != 2 {
		t.Fatalf("local-only bypass negative: layer=%s err=%v calls=%d", layer, err, calls.Load())
	}
	if _, layer, _, err := s.Get(t.Context(), id, false); err != nil || layer != music.Memory || calls.Load() != 2 {
		t.Fatalf("local artwork not cached: layer=%s err=%v calls=%d", layer, err, calls.Load())
	}
	// Negative entries obey the 64-entry memory limit: the first failure is evicted.
	firstFailure := "https://i.scdn.co/image/failure-0"
	for i := range 70 {
		failureID := fmt.Sprintf("https://i.scdn.co/image/failure-%d", i)
		if _, _, _, err := s.Get(t.Context(), failureID, false); err == nil {
			t.Fatalf("failure %d unexpectedly succeeded", i)
		}
	}
	before := calls.Load()
	if _, layer, _, err := s.Get(t.Context(), firstFailure, false); err == nil || layer == music.Memory || calls.Load() != before+1 {
		t.Fatalf("evicted failure not refetched: layer=%s err=%v calls=%d", layer, err, calls.Load())
	}
	before = calls.Load()
	if _, layer, _, err := s.Get(t.Context(), "https://i.scdn.co/image/failure-69", false); err == nil || layer != music.Memory || calls.Load() != before {
		t.Fatalf("recent failure not cached: layer=%s err=%v calls=%d", layer, err, calls.Load())
	}
}

func TestNegativeCacheDoesNotStoreCancellationOrMissingLocal(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	data := fixturePNG(t)
	rt := transportFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			cancel()
			return nil, r.Context().Err()
		}
		return fixtureResponse(data), nil
	})
	s, err := assets.NewWithConfig(t.Context(), t.TempDir(), music.ArtworkPolicy{}, rt, assets.Config{NetworkQuietPeriod: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	id := "https://i.scdn.co/image/cancel-no-poison"
	if _, _, _, err := s.Get(t.Context(), id, true); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing local: %v", err)
	}
	if _, _, _, err := s.Get(ctx, id, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled owner: %v", err)
	}
	deadline, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	for {
		_, layer, _, err := s.Get(deadline, id, false)
		if err == nil {
			if layer != music.Provider || calls.Load() != 2 {
				t.Fatalf("retry: layer=%s calls=%d", layer, calls.Load())
			}
			break
		}
		if deadline.Err() != nil {
			t.Fatalf("canceled transport poisoned retry: %v (last error %v)", deadline.Err(), err)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("retry: %v", err)
		}
	}
}
