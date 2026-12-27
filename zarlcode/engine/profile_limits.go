package engine

import (
	"context"
	"errors"

	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
)

// A turn shares these bounds across its root, siblings and descendants.
// After initialization only refreshProfiles accesses the map, under the
// catalogue scan lock. Do not retain profile bodies in this history.
type profileLimits map[string]profileLimit

type profileLimit struct {
	source string
	mode   spawn.SpawnMode
}

func newProfileLimits(view discoveryView) profileLimits {
	limits := make(profileLimits, len(view.agents))
	limits.observe(view)
	return limits
}

func (limits profileLimits) observe(view discoveryView) {
	// A rejected definition is not an unknown name, even if it disappears
	// before the next scan. Only a fresh turn can establish its authority.
	for name := range view.invalidAgents {
		limits[name] = profileLimit{}
	}
	for _, agent := range view.agents {
		limit, seen := limits[agent.Name]
		if !seen {
			limit.source = agent.Source
		}
		limit.mode = limit.mode.Restrict(spawn.SpawnMode(agent.Mode))
		limits[agent.Name] = limit
	}
}

// A list and a named dispatch both observe one complete scan. Capture the
// view and the restriction together; never hold scan while building a runner.
func (c *RuntimeCatalog) refreshProfiles(ctx context.Context, limits profileLimits, name string) (discoveryView, spawn.SpawnMode, error) {
	c.scan.Lock()
	defer c.scan.Unlock()
	c.reloadCatalog(ctx, c.snapshot().wsRoot)
	if err := context.Cause(ctx); err != nil {
		return discoveryView{}, "", err
	}
	view := c.snapshot()
	if limits != nil {
		limits.observe(view)
	}
	if name == "" {
		return view, "", nil
	}
	limit, seen := limits[name]
	agent, found := view.agentByName[name]
	if view.agentScanIncomplete || view.invalidAgents[name] {
		return discoveryView{}, "", errors.New("agent profile unavailable")
	}
	if !seen && !found {
		return discoveryView{}, "", spawn.ErrUnknownAgent
	}
	// Deleting a workspace override must not silently select a lower-priority
	// definition or run the parent. A new turn can admit a different source.
	if !seen {
		limit.source = agent.Source
	}
	if !found || agent.Source != limit.source {
		return discoveryView{}, "", errors.New("agent profile unavailable")
	}
	// Recompute the effective ceiling from the current registration on every
	// dispatch. The retained limit prevents a profile from widening a task, while
	// the current mode lets an explicit catalogue refresh narrow it immediately.
	mode := limit.mode.Restrict(spawn.SpawnMode(agent.Mode))
	if !mode.Valid() {
		mode = spawn.SpawnMode(agent.Mode)
	}
	return view, mode, nil
}
