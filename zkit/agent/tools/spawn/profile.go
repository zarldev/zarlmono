package spawn

import (
	"context"
	"errors"
	"fmt"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/options"
)

// ErrUnknownAgent allows configured routing recovery for an unrecognized
// name. A missing previously advertised profile is never an ordinary miss.
var ErrUnknownAgent = errors.New("unknown agent")

// ResolvedProfile binds a named runner to the mode of the definition used to
// build it. An empty mode imposes no additional restriction.
type ResolvedProfile struct {
	Runner *runner.Runner
	Mode   SpawnMode
}

// ProfileResolver resolves one consistent snapshot at dispatch. Return
// ErrUnknownAgent only for an ordinary miss, not for a lost or invalid profile.
type ProfileResolver func(context.Context, string) (ResolvedProfile, error)

// WithProfileResolver selects live profile resolution in preference to a
// legacy runner-only resolver. Resolution errors other than an ordinary miss
// prevent dispatch, even with a planner or parent fallback configured.
func WithProfileResolver(resolve ProfileResolver) options.Option[Tool] {
	return func(t *Tool) { t.resolveProfile = resolve }
}

// Resolve explicit and configured names before planner rescue: a freshly
// added profile may not yet be on the planner's closed candidate list.
func (t *Tool) profile(ctx context.Context, name string) (ResolvedProfile, *tools.Error) {
	if t.resolveProfile == nil || name == "" {
		return ResolvedProfile{}, nil
	}
	candidate, known := findAgentCandidate(t.plannerAgents, name)
	profile, err := t.resolveProfile(ctx, name)
	if cause := context.Cause(ctx); cause != nil {
		return ResolvedProfile{}, tools.Transient("agent_spawn", cause)
	}
	if !known && errors.Is(err, ErrUnknownAgent) {
		return ResolvedProfile{}, nil
	}
	if err != nil || profile.Runner == nil || (profile.Mode != "" && !profile.Mode.Valid()) {
		return ResolvedProfile{}, tools.Validation("agent_spawn", fmt.Sprintf("agent profile %q unavailable; check list_agents", name))
	}
	profile.Mode = stricterMode(candidate.Mode, profile.Mode)
	return profile, nil
}
