package backends_test

import (
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
)

func TestRouteCachePolicyShape(t *testing.T) {
	valid := []backends.RouteCachePolicy{{}, {Mode: backends.RouteCacheModes.CACHEDEFAULT}, {Mode: backends.RouteCacheModes.CACHEDISABLED}, {Mode: backends.RouteCacheModes.CACHEEXPLICIT, StaticTTL: backends.RouteCacheTTLs.CACHETTL1H, RollingTTL: backends.RouteCacheTTLs.CACHETTL5M, System: true, Tools: true}}
	for _, p := range valid {
		if err := backends.ValidateRouteCachePolicy(p); err != nil {
			t.Fatalf("valid policy %+v: %v", p, err)
		}
	}
	invalidMode, _ := backends.ParseRouteCacheMode("missing")
	invalidTTL, _ := backends.ParseRouteCacheTTL("missing")
	invalid := []backends.RouteCachePolicy{{Mode: invalidMode}, {Mode: backends.RouteCacheModes.CACHEEXPLICIT, StaticTTL: invalidTTL}, {Mode: backends.RouteCacheModes.CACHEDEFAULT, System: true}, {Mode: backends.RouteCacheModes.CACHEDISABLED, RollingTTL: backends.RouteCacheTTLs.CACHETTL5M}, {Mode: backends.RouteCacheModes.CACHEINHERIT, Tools: true}}
	for _, p := range invalid {
		if err := backends.ValidateRouteCachePolicy(p); !errors.Is(err, backends.ErrInvalidRouteCachePolicy) {
			t.Fatalf("invalid policy %+v: %v", p, err)
		}
	}
}
