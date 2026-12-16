package engine

import (
	"context"

	"github.com/zarldev/zarlmono/zarlcode/instructions"
)

type instructionView struct {
	docs            []instructions.Document
	nested          []instructions.NestedDoc
	instructionErrs []error
}

func (c *RuntimeCatalog) refreshDiscovery(ctx context.Context, root string) (discoveryView, error) {
	c.scan.Lock()
	defer c.scan.Unlock()
	next := prepareCatalog(ctx, root)
	docs, errs := instructions.DiscoverRootContext(ctx, root, instructions.DefaultMaxBytes)
	nested, nestedErrs := instructions.ListNestedContext(ctx, root)
	next.instructionView = instructionView{docs: docs, nested: nested, instructionErrs: append(errs, nestedErrs...)}
	if err := c.publish(ctx, next); err != nil {
		return discoveryView{}, err
	}
	return next, nil
}

func (v discoveryView) diagnostics() []string {
	var messages []string
	for _, err := range v.instructionErrs {
		messages = append(messages, "instructions: "+err.Error())
	}
	for _, err := range v.lastErrs {
		messages = append(messages, "catalog: "+err.Error())
	}
	return messages
}

// DiscoveryReport describes a single published workspace scan. Diagnostics
// identify skipped entries; valid siblings are available immediately.
type DiscoveryReport struct {
	Skills, Agents, Hooks                int
	RootInstructions, NestedInstructions int
	Diagnostics                          []string
}

// ReloadDiscovery replaces workspace discovery while idle. It never executes
// hooks, starts a turn or changes the conversation. Cancellation before
// publication leaves the previous view intact.
func (l *LiveRunner) ReloadDiscovery(ctx context.Context) (DiscoveryReport, error) {
	reservation, err := l.ReserveRuntime()
	if err != nil {
		return DiscoveryReport{}, err
	}
	defer reservation.Release()
	v, err := l.catalog.refreshDiscovery(ctx, l.ws.Root())
	if err != nil {
		return DiscoveryReport{}, err
	}
	return DiscoveryReport{Skills: len(v.skills), Agents: len(v.agents), Hooks: len(v.hooks), RootInstructions: len(v.docs), NestedInstructions: len(v.nested), Diagnostics: v.diagnostics()}, nil
}
