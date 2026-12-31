// Package capability defines the desktop-facing catalog of available harness capabilities.
// It describes capabilities only; execution remains owned by the harness.
package capability

import (
	"fmt"
	"sort"
	"strings"
)

type Kind string

const (
	KindCommand      Kind = "command"
	KindTool         Kind = "tool"
	KindAgent        Kind = "agent"
	KindSkill        Kind = "skill"
	KindPanel        Kind = "panel"
	KindTheme        Kind = "theme"
	KindTaskProvider Kind = "task-provider"
)

type ID string

// AgentProfile is the display-safe subset of a named definition. It carries
// neither instructions nor runtime facts or authority to dispatch tools.
type AgentProfile struct {
	Provider, Model, Mode string
	MaxIterations         int
	ThinkingRequested     bool
	ToolOutputFormat      string
	WorkspaceDeclared     bool
}

type Descriptor struct {
	ID               ID
	Kind             Kind
	Title            string
	Description      string
	Source           string
	Version          string
	Permission       string
	EnabledByDefault bool
	Agent            AgentProfile // only for KindAgent
	Metadata         map[string]string
}

func (d Descriptor) Valid() error {
	if strings.TrimSpace(string(d.ID)) == "" {
		return fmt.Errorf("capability ID is required")
	}
	if d.Kind == "" {
		return fmt.Errorf("capability %q kind is required", d.ID)
	}
	if strings.TrimSpace(d.Title) == "" {
		return fmt.Errorf("capability %q title is required", d.ID)
	}
	return nil
}

type Catalog struct {
	items map[ID]Descriptor
}

func NewCatalog(items ...Descriptor) (*Catalog, error) {
	c := &Catalog{items: make(map[ID]Descriptor, len(items))}
	for _, item := range items {
		if err := c.Register(item); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (c *Catalog) Register(item Descriptor) error {
	if err := item.Valid(); err != nil {
		return err
	}
	if _, exists := c.items[item.ID]; exists {
		return fmt.Errorf("capability %q is already registered", item.ID)
	}
	item.Metadata = cloneMetadata(item.Metadata)
	c.items[item.ID] = item
	return nil
}

func (c *Catalog) Get(id ID) (Descriptor, bool) {
	item, ok := c.items[id]
	if !ok {
		return Descriptor{}, false
	}
	item.Metadata = cloneMetadata(item.Metadata)
	return item, true
}

func (c *Catalog) Snapshot() []Descriptor {
	items := make([]Descriptor, 0, len(c.items))
	for _, item := range c.items {
		item.Metadata = cloneMetadata(item.Metadata)
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

func cloneMetadata(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}
