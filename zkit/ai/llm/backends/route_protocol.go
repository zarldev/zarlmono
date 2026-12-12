package backends

import (
	"context"
	"errors"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// ErrRouteProtocolNotFound reports that an exact provider/alias pair has no policy.
var ErrRouteProtocolNotFound = errors.New("route protocol not found")

// RouteProtocolStore persists concrete wire protocols by configured provider name
// and exact opaque alias. Keys are nonempty UTF-8, without normalization. Missing
// reads return ErrRouteProtocolNotFound; deletes are idempotent. Unknown is not a
// stored policy. This optional capability does not widen Store.
type RouteProtocolStore interface {
	GetRouteProtocol(ctx context.Context, provider, alias string) (llm.ModelProtocol, error)
	SetRouteProtocol(ctx context.Context, provider, alias string, protocol llm.ModelProtocol) error
	DeleteRouteProtocol(ctx context.Context, provider, alias string) error
}
