package backends

import (
	"context"
	"errors"
	"fmt"
)

var (
	// ErrRouteCachePolicyNotFound means the exact provider/alias has no saved policy.
	ErrRouteCachePolicyNotFound = errors.New("route cache policy not found")
	// ErrInvalidRouteCachePolicy means a policy or stored representation is malformed.
	ErrInvalidRouteCachePolicy = errors.New("invalid route cache policy")
	// ErrRouteCachePolicyVersion means a stored policy uses an unsupported version.
	ErrRouteCachePolicyVersion = errors.New("unsupported route cache policy version")
)

// RouteCachePolicy is comparable alias-specific cache marker intent, not evidence
// of upstream caching. The zero value inherits the saved alias policy at runtime.
type RouteCachePolicy struct {
	Mode                  RouteCacheMode
	StaticTTL, RollingTTL RouteCacheTTL
	System, Tools         bool
}

// ValidateRouteCachePolicy checks the generic value shape; adapter-specific
// protocol and marker support are checked when the policy is applied.
func ValidateRouteCachePolicy(policy RouteCachePolicy) error {
	switch policy.Mode {
	case RouteCacheModes.CACHEINHERIT, RouteCacheModes.CACHEDEFAULT, RouteCacheModes.CACHEDISABLED, RouteCacheModes.CACHEEXPLICIT:
	default:
		return fmt.Errorf("%w: unknown mode", ErrInvalidRouteCachePolicy)
	}
	switch policy.StaticTTL {
	case RouteCacheTTLs.CACHETTLDEFAULT, RouteCacheTTLs.CACHETTL5M, RouteCacheTTLs.CACHETTL1H:
	default:
		return fmt.Errorf("%w: unknown static lifetime", ErrInvalidRouteCachePolicy)
	}
	switch policy.RollingTTL {
	case RouteCacheTTLs.CACHETTLDEFAULT, RouteCacheTTLs.CACHETTL5M, RouteCacheTTLs.CACHETTL1H:
	default:
		return fmt.Errorf("%w: unknown rolling lifetime", ErrInvalidRouteCachePolicy)
	}
	if policy.Mode != RouteCacheModes.CACHEEXPLICIT && (policy.StaticTTL != RouteCacheTTLs.CACHETTLDEFAULT || policy.RollingTTL != RouteCacheTTLs.CACHETTLDEFAULT || policy.System || policy.Tools) {
		return fmt.Errorf("%w: non-explicit policy carries marker settings", ErrInvalidRouteCachePolicy)
	}
	return nil
}

// RouteCachePolicyStore persists saved non-inherited policies by exact opaque
// nonempty UTF-8 provider and alias. Missing reads return ErrRouteCachePolicyNotFound;
// deletion is idempotent. It is an optional capability, independent of Store.
type RouteCachePolicyStore interface {
	GetRouteCachePolicy(context.Context, string, string) (RouteCachePolicy, error)
	SetRouteCachePolicy(context.Context, string, string, RouteCachePolicy) error
	DeleteRouteCachePolicy(context.Context, string, string) error
}
