package runtime

import (
	"cmp"
	"slices"
	"time"
)

// Lane positions one actual run on the shared session clock. Fractions are
// relative to the first observed start and last observed finish (or now).
type Lane struct {
	Agent      Agent
	Depth      int
	Offset     time.Duration
	Start, End float64
	Timed      bool
}

// Timeline keeps each subtree together with active and recent runs first.
// Unknown parents and incomplete records remain selectable, without inventing
// timestamps. A malformed cycle cannot duplicate or hide a run.
func (s Snapshot) Timeline(now time.Time) []Lane {
	ordered := make([]Agent, 0, len(s.Agents))
	var earliest, latest time.Time
	for _, agent := range s.Agents {
		ordered = append(ordered, agent)
		if agent.StartedAt.IsZero() {
			continue
		}
		if earliest.IsZero() || agent.StartedAt.Before(earliest) {
			earliest = agent.StartedAt
		}
		end := agent.FinishedAt
		if end.IsZero() {
			end = now
		}
		if end.After(latest) {
			latest = end
		}
	}
	slices.SortFunc(ordered, func(a, b Agent) int {
		// Untimed archived rows follow live runs, newest recorded turn first.
		if a.RecordOrder != 0 || b.RecordOrder != 0 {
			if a.RecordOrder == 0 {
				return -1
			}
			if b.RecordOrder == 0 {
				return 1
			}
			return cmp.Or(cmp.Compare(b.RecordOrder, a.RecordOrder), cmp.Compare(a.ID, b.ID))
		}
		if a.FinishedAt.IsZero() != b.FinishedAt.IsZero() {
			if a.FinishedAt.IsZero() {
				return -1
			}
			return 1
		}
		return cmp.Or(b.StartedAt.Compare(a.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	children := make(map[string][]Agent)
	for _, a := range ordered {
		children[a.ParentID] = append(children[a.ParentID], a)
	}
	span := latest.Sub(earliest)
	lanes := make([]Lane, 0, len(ordered))
	visited := make(map[string]bool, len(ordered))
	var visit func(Agent, int)
	visit = func(a Agent, depth int) {
		if visited[a.ID] {
			return
		}
		visited[a.ID] = true
		lane := Lane{Agent: a, Depth: depth}
		end := a.FinishedAt
		if end.IsZero() {
			end = now
		}
		if !a.StartedAt.IsZero() && !end.Before(a.StartedAt) {
			lane.Timed = true
			lane.Offset = a.StartedAt.Sub(earliest)
			if span > 0 {
				lane.Start = float64(lane.Offset) / float64(span)
				lane.End = float64(end.Sub(earliest)) / float64(span)
			}
		}
		lanes = append(lanes, lane)
		for _, child := range children[a.ID] {
			visit(child, depth+1)
		}
	}
	for _, a := range ordered {
		if _, ok := s.Agents[a.ParentID]; a.ParentID == "" || !ok {
			visit(a, 0)
		}
	}
	for _, a := range ordered {
		visit(a, 0)
	}
	return lanes
}
