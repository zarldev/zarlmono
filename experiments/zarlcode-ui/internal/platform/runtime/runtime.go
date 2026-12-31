// Package runtime contains immutable UI projections of harness activity.
// Adapters may build these projections from runner and TurnRecorder events.
package runtime

import (
	"slices"
	"sort"
	"strings"
	"time"
)

type EventKind string

const (
	EventTaskStarted      EventKind = "task.started"
	EventTaskFinished     EventKind = "task.finished"
	EventAgentStarted     EventKind = "agent.started"
	EventAgentFinished    EventKind = "agent.finished"
	EventToolStarted      EventKind = "tool.started"
	EventToolFinished     EventKind = "tool.finished"
	EventApprovalRequired EventKind = "approval.required"
)

// Evidence contains only display-safe values. Token subtotals are not added to the total.
type Evidence struct {
	Result, Skills                                  string
	Iterations                                      int
	Tokens, InputTokens, OutputTokens, CachedTokens int
	UsageReported                                   bool
}

type Event struct {
	Evidence
	Sequence           uint64
	At                 time.Time
	Kind               EventKind
	TaskID             string
	AgentID            string
	ParentAgentID      string
	ParentInvocationID string
	InvocationID       string
	CapabilityID       string
	Status             string
	Summary            string
	Name               string
	Provider           string
	Model              string
	Duration           time.Duration
	Root               bool // root conversation, rather than a delegated conversation
	Spawn              bool // tool event for a child launch
}

type Agent struct {
	Evidence
	// RecordOrder is nonzero for archived runs, which do not have a live clock.
	RecordOrder   int
	ID            string
	ParentID      string
	Purpose       string
	TaskID        string
	Name          string
	Provider      string
	Model         string
	Status        string
	LatestSummary string
	StartedAt     time.Time
	FinishedAt    time.Time
	UpdatedAt     time.Time
	Duration      time.Duration
}

type Snapshot struct {
	Sequence uint64
	Agents   map[string]Agent
	Events   []Event
}

func (s Snapshot) Agent(id string) (Agent, bool) {
	agent, ok := s.Agents[id]
	return agent, ok
}

// Elapsed returns the recorded duration for a finished agent, or the live
// duration at now for an agent that is still running.
func (a Agent) Elapsed(now time.Time) time.Duration {
	if a.Duration > 0 || !a.FinishedAt.IsZero() {
		if a.Duration > 0 {
			return a.Duration
		}
		if !a.StartedAt.IsZero() {
			return max(0, a.FinishedAt.Sub(a.StartedAt))
		}
	}
	if a.StartedAt.IsZero() || now.Before(a.StartedAt) {
		return 0
	}
	return now.Sub(a.StartedAt)
}

// FormatDuration gives task rows one consistent compact duration format.
func FormatDuration(duration time.Duration) string {
	if duration < time.Millisecond {
		return "<1 ms"
	}
	if duration < time.Second {
		return duration.Round(time.Millisecond).String()
	}
	return duration.Round(time.Second).String()
}

// Projector is confined to a single thread’s event consumer.
type Projector struct {
	owners        map[string]string
	snapshot      Snapshot
	root          string
	children      []string
	pendingSpawns map[string]struct{}
	failedSpawns  int
}

func NewProjector() *Projector {
	return &Projector{owners: make(map[string]string), snapshot: Snapshot{Agents: make(map[string]Agent)}}
}

func (p *Projector) Apply(event Event) {
	if event.Sequence == 0 {
		event.Sequence = p.snapshot.Sequence + 1
	}
	if event.Sequence <= p.snapshot.Sequence {
		return
	}
	if event.Kind == EventToolStarted && event.InvocationID != "" {
		p.owners[event.InvocationID] = event.TaskID
	}
	if event.Kind == EventAgentStarted && event.ParentInvocationID != "" && event.ParentAgentID == "" {
		event.ParentAgentID = p.owners[event.ParentInvocationID]
	}
	p.projectDelegation(event)
	p.snapshot.Sequence = event.Sequence
	p.snapshot.Events = append(p.snapshot.Events, event)
	if event.AgentID == "" {
		return
	}
	agent := p.snapshot.Agents[event.AgentID]
	if event.Kind == EventAgentStarted {
		agent = Agent{Purpose: event.Summary}
	}
	agent.ID = event.AgentID
	if event.ParentAgentID != "" {
		agent.ParentID = event.ParentAgentID
	}
	if event.TaskID != "" {
		agent.TaskID = event.TaskID
	}
	if event.Name != "" {
		agent.Name = event.Name
	}
	if event.Provider != "" {
		agent.Provider = event.Provider
	}
	if event.Model != "" {
		agent.Model = event.Model
	}
	if agent.StartedAt.IsZero() {
		agent.StartedAt = event.At
	}
	agent.UpdatedAt = event.At
	if event.Status != "" && (event.Kind == EventAgentStarted || event.Kind == EventAgentFinished || agent.Status == "") {
		agent.Status = event.Status
	}
	if event.Summary != "" {
		agent.LatestSummary = event.Summary
	}
	if event.Kind == EventAgentFinished {
		agent.FinishedAt = event.At
		agent.Duration = event.Duration
		if event.Evidence.Skills == "" {
			event.Evidence.Skills = agent.Skills
		}
		agent.Evidence = event.Evidence
		if agent.Duration <= 0 && !agent.StartedAt.IsZero() {
			agent.Duration = event.At.Sub(agent.StartedAt)
		}
	}
	p.snapshot.Agents[event.AgentID] = agent
}

// Delegation is the current root turn's child activity. Focus is the most
// recent active child, otherwise the most recent failed or settled child.
type Delegation struct {
	Active, Starting, Completed, Failed, Stopped int
	Focus                                        Agent
}

func (p *Projector) projectDelegation(event Event) {
	switch event.Kind {
	case EventAgentStarted:
		switch {
		case event.Root:
			p.root = event.AgentID
			clear(p.children)
			p.children = p.children[:0]
			clear(p.pendingSpawns)
			p.failedSpawns = 0
		case p.root != "" && event.ParentAgentID == p.root:
			p.children = append(p.children, event.AgentID)
			delete(p.pendingSpawns, event.ParentInvocationID)
		}
	case EventToolStarted:
		if p.root != "" && event.TaskID == p.root && event.Spawn && event.InvocationID != "" {
			if p.pendingSpawns == nil {
				p.pendingSpawns = make(map[string]struct{})
			}
			p.pendingSpawns[event.InvocationID] = struct{}{}
		}
	case EventToolFinished:
		// A successful receipt may arrive before the child conversation. Keep
		// it pending until that child publishes the matching parent execution ID.
		if _, pending := p.pendingSpawns[event.InvocationID]; pending && event.Status == "failed" {
			delete(p.pendingSpawns, event.InvocationID)
			p.failedSpawns++
		}
	}
}

// Delegation returns a compact value without copying agent or event history.
// since excludes the preceding turn while a new root is still starting up.
func (p *Projector) Delegation(since time.Time) Delegation {
	if p.root == "" || p.snapshot.Agents[p.root].StartedAt.Before(since) {
		return Delegation{}
	}
	summary := Delegation{Starting: len(p.pendingSpawns), Failed: p.failedSpawns}
	var focusRank int
	for _, id := range p.children {
		child := p.snapshot.Agents[id]
		var rank int
		switch {
		case child.FinishedAt.IsZero():
			summary.Active++
			rank = 3
		case child.Status == "completed":
			summary.Completed++
			rank = 1
		case child.Status == "cancelled":
			summary.Stopped++
			rank = 2
		default:
			summary.Failed++
			rank = 2
		}
		if rank >= focusRank {
			summary.Focus, focusRank = child, rank
		}
	}
	return summary
}

// RecordSkill marks confirmed loads only. Tool requests and previews never count.
func (p *Projector) RecordSkill(task, name string) {
	agent, ok := p.snapshot.Agents[task]
	if !ok || name == "" {
		return
	}
	if agent.Skills == "" {
		agent.Skills = name
	} else if !slices.Contains(strings.Split(agent.Skills, ", "), name) {
		agent.Skills += ", " + name
	}
	p.snapshot.Agents[task] = agent
}

// Restore installs one saved occurrence without producing a synthetic live event.
func (p *Projector) Restore(agent Agent, order int) {
	agent.RecordOrder = order
	p.snapshot.Agents[agent.ID] = agent
}

// Agent returns a single value without cloning the session event history.
func (p *Projector) Agent(id string) (Agent, bool) { return p.snapshot.Agent(id) }

func (p *Projector) Snapshot() Snapshot {
	out := Snapshot{
		Sequence: p.snapshot.Sequence,
		Agents:   make(map[string]Agent, len(p.snapshot.Agents)),
		Events:   append([]Event(nil), p.snapshot.Events...),
	}
	for id, agent := range p.snapshot.Agents {
		out.Agents[id] = agent
	}
	return out
}

func (s Snapshot) AgentsSorted() []Agent {
	items := make([]Agent, 0, len(s.Agents))
	for _, agent := range s.Agents {
		items = append(items, agent)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ParentID != items[j].ParentID {
			return items[i].ParentID < items[j].ParentID
		}
		return items[i].ID < items[j].ID
	})
	return items
}
