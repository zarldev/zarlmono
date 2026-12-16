package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/zarldev/zarlmono/zarlcode/catalog"
)

// RuntimeCatalog is the v2 live-run catalogue: a concurrency-safe snapshot of
// the skills, named sub-agents, and command hooks discoverable from the
// current workspace. It is
// intentionally backed by the charm-free zarlcode/catalog package (not the v1
// tui package) so v2 can share the on-disk format without importing bubbletea v1.
type RuntimeCatalog struct {
	// Serialise scans, not readers. Always acquire scan before mu; readers
	// take only mu and never wait for filesystem work or prompt rendering.
	scan sync.Mutex
	mu   sync.RWMutex
	discoveryView
}

// Published values (including maps and slices) are immutable. Clone slices
// before handing them to an external consumer.
type discoveryView struct {
	instructionView

	wsRoot string
	skills []catalog.Skill
	agents []catalog.Agent
	hooks  []catalog.Hook

	skillByName         map[string]catalog.Skill
	agentByName         map[string]catalog.Agent
	lastErrs            []error
	agentScanIncomplete bool
	invalidAgents       map[string]bool
}

// NewRuntimeCatalog loads a runtime catalog rooted at wsRoot.
func NewRuntimeCatalog(wsRoot string) *RuntimeCatalog {
	c := &RuntimeCatalog{}
	c.Reload(wsRoot)
	return c
}

// Reload re-reads the skill/agent directories. Individual malformed files are
// collected and retained, but valid entries still replace the previous snapshot.
func (c *RuntimeCatalog) Reload(wsRoot string) []error {
	return c.ReloadContext(context.Background(), wsRoot)
}

// ReloadContext reloads with cooperative cancellation. Cancellation leaves the
// previously published snapshot, workspace, and diagnostics unchanged.
func (c *RuntimeCatalog) ReloadContext(ctx context.Context, wsRoot string) []error {
	if c == nil {
		return nil
	}
	c.scan.Lock()
	defer c.scan.Unlock()
	return c.reloadCatalog(ctx, wsRoot)
}

func (c *RuntimeCatalog) snapshot() discoveryView {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.discoveryView
}

func (c *RuntimeCatalog) reloadCatalog(ctx context.Context, wsRoot string) []error {
	next := prepareCatalog(ctx, wsRoot)
	current := c.snapshot()
	if current.wsRoot == wsRoot {
		next.instructionView = current.instructionView
	}
	if err := c.publish(ctx, next); err != nil {
		return []error{err}
	}
	return slices.Clone(next.lastErrs)
}

func prepareCatalog(ctx context.Context, wsRoot string) discoveryView {
	skills, skillErrs := catalog.LoadSkillsContext(ctx, wsRoot)
	agents, agentErrs := catalog.LoadAgentsContext(ctx, wsRoot)
	hooks, hookErrs := catalog.LoadHooksContext(ctx, wsRoot)

	skillByName := make(map[string]catalog.Skill, len(skills))
	for _, s := range skills {
		skillByName[s.Name] = s
	}
	agentByName := make(map[string]catalog.Agent, len(agents))
	for _, a := range agents {
		agentByName[a.Name] = a
	}
	invalid := make(map[string]bool, len(agentErrs))
	incomplete := false
	for _, err := range agentErrs {
		if rejected, ok := errors.AsType[*catalog.InvalidAgentError](err); ok {
			if !rejected.Shadowed {
				invalid[rejected.Name] = true
			}
		} else {
			// An unreadable directory or unparseable file might shadow any name.
			incomplete = true
		}
	}
	errs := append(append(append([]error{}, skillErrs...), agentErrs...), hookErrs...)

	return discoveryView{wsRoot: wsRoot, skills: skills, agents: agents, hooks: hooks,
		skillByName: skillByName, agentByName: agentByName, lastErrs: errs,
		agentScanIncomplete: incomplete, invalidAgents: invalid}
}

func (c *RuntimeCatalog) publish(ctx context.Context, next discoveryView) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	c.discoveryView = next
	return nil
}

// ReloadCurrent re-reads the catalogue from its last configured workspace root.
func (c *RuntimeCatalog) ReloadCurrent() []error {
	return c.ReloadCurrentContext(context.Background())
}

// ReloadCurrentContext reloads the current workspace without publishing a
// cancelled refresh.
func (c *RuntimeCatalog) ReloadCurrentContext(ctx context.Context) []error {
	if c == nil {
		return nil
	}
	c.scan.Lock()
	defer c.scan.Unlock()
	return c.reloadCatalog(ctx, c.snapshot().wsRoot)
}

func (c *RuntimeCatalog) Errors() []error {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]error(nil), c.lastErrs...)
}

func (c *RuntimeCatalog) Skills() []catalog.Skill {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]catalog.Skill(nil), c.skills...)
}

func (c *RuntimeCatalog) Hooks() []catalog.Hook {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]catalog.Hook(nil), c.hooks...)
}

func (c *RuntimeCatalog) Agents() []catalog.Agent {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]catalog.Agent(nil), c.agents...)
}

func (c *RuntimeCatalog) Skill(name string) (catalog.Skill, bool) {
	if c == nil {
		return catalog.Skill{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.skillByName[strings.TrimSpace(name)]
	return s, ok
}

func (c *RuntimeCatalog) Agent(name string) (catalog.Agent, bool) {
	if c == nil {
		return catalog.Agent{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	a, ok := c.agentByName[strings.TrimSpace(name)]
	return a, ok
}

func (c *RuntimeCatalog) SkillNames() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.skillByName))
	for n := range c.skillByName {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func (c *RuntimeCatalog) AgentNames() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.agentByName))
	for n := range c.agentByName {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Lookup adapts RuntimeCatalog to guardrails.SkillLookup. By convention, a skill
// named after a tool ("edit", "bash", etc.) is a recovery recipe for failures
// from that tool.
func (c *RuntimeCatalog) Lookup(toolName string) (string, bool) {
	s, ok := c.Skill(toolName)
	if !ok {
		return "", false
	}
	return s.Source, true
}
