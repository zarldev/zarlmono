package ui

import (
	"fmt"
	"strings"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

// ActivityEntry is one historical message and its tool occurrence, if any.
type ActivityEntry struct {
	Who, Text string
	ID        int
	Call      session.Call
}

// ActivityRow describes a message's disclosure group and aggregate header.
type ActivityRow struct {
	Group    int // one-based occurrence of the disclosure header
	Count    int // child calls for a program; runs for a shell group
	Status   ActivityState
	Header   bool
	Members  []int  // header only: recorded occurrence IDs, in start order
	Summary  string // short description of the operations, excluding wrappers
	Failures int
	Skipped  int
	Running  int
}

// singleOperation returns the only child of a settled, successful program.
// A real batch or a wrapper with its own failure keeps its disclosure row.
func (g ActivityRow) singleOperation(t *session.Thread) int {
	if !g.Header || len(g.Members) != 2 {
		return 0
	}
	parent := t.Tool(g.Group)
	if parent.Kind != session.ActivityBatch || !parent.Done || callFailed(parent) {
		return 0
	}
	return g.Members[1]
}

// GroupActivity projects the entire history so late children update earlier
// headers. Parent keys also link restored occurrences without Children lists.
func GroupActivity(entries []ActivityEntry) []ActivityRow {
	rows := make([]ActivityRow, len(entries))
	byKey := make(map[string]int)
	program := func(i int) int {
		for parent := entries[i].Call.Parent; parent != ""; {
			p, ok := byKey[parent]
			if !ok || p >= i {
				break
			}
			if entries[p].Call.Name == "program" {
				return rows[p].Group
			}
			i = p // each ancestor must precede the previous occurrence
			parent = entries[p].Call.Parent
		}
		return 0
	}
	for i, e := range entries {
		if e.Who == "you" {
			clear(byKey)
		}
		if e.Who != "tool" || e.ID == 0 {
			continue
		}
		if root := program(i); root != 0 {
			rows[i].Group = root
		} else if e.Call.Name == "program" {
			rows[i].Group = e.ID
		} else if e.Call.Name == "bash" {
			if i > 0 && e.Call.Parent == "" && entries[i-1].Who == "tool" && entries[i-1].Call.Name == "bash" && entries[i-1].Call.Parent == "" && rows[i-1].Group != 0 {
				rows[i].Group = rows[i-1].Group
			} else {
				rows[i].Group = e.ID
			}
		}
		if e.Call.Key != "" {
			byKey[e.Call.Key] = i
		}
	}
	for i, e := range entries {
		if e.Who == "diff" && i > 0 && (entries[i-1].Who == "tool" || entries[i-1].Who == "diff") {
			rows[i].Group = rows[i-1].Group
		}
	}
	// Keep occurrence IDs, not copies of tool payloads, on the display header.
	headers := make(map[int]int)
	for i, e := range entries {
		root := rows[i].Group
		if root == 0 || e.Who != "tool" {
			continue
		}
		if e.ID == root {
			headers[root] = i
		}
		h := &rows[headers[root]]
		h.Members = append(h.Members, e.ID)
		if e.ID == root && e.Call.Name == "program" {
			continue // The wrapper has its own outcome, not another operation.
		}
		h.Count++
		switch {
		case e.Call.SkipReason != "":
			h.Skipped++
		case callFailed(e.Call):
			h.Failures++
		case !e.Call.Done:
			h.Running++
		}
	}
	for _, idx := range headers {
		h := &rows[idx]
		if len(h.Members) < 2 {
			continue
		}
		h.Header = true
		root := entries[idx].Call
		switch {
		case h.Failures > 0 || callFailed(root):
			h.Status = ActivityStates.FAILED
		case h.Running > 0 || !root.Done:
			h.Status = ActivityStates.RUNNING
		case h.Skipped > 0:
			h.Status = ActivityStates.SKIPPED
		default:
			h.Status = ActivityStates.DONE
		}
	}
	for i := range rows {
		if root := rows[i].Group; root != 0 && !rows[headers[root]].Header {
			rows[i].Group = 0
			rows[i].Members = nil
		}
	}
	return rows
}

func callFailed(call session.Call) bool {
	return call.Failure != "" || call.Exit != "" && call.Exit != "exit 0"
}

// Count the recorded operations, not distinct files or inferred intentions.
func batchSummary(t *session.Thread, group ActivityRow) string {
	ids := group.Members
	if t.Tool(group.Group).Name == "program" {
		ids = ids[1:]
	}
	if len(ids) == 1 {
		return summary(t.Tool(ids[0]))
	}
	var names []string
	counts := make(map[string]int)
	for _, id := range ids {
		name := t.Tool(id).Name
		switch name {
		case "read", "write", "edit":
		case "bash":
			name = "command"
		case "grep", "glob", "retrieve_code":
			name = "search"
		case "ls", "file_map":
			name = "listing"
		default:
			name = "action"
		}
		if counts[name] == 0 {
			names = append(names, name)
		}
		counts[name]++
	}
	if len(names) > 3 {
		return fmt.Sprintf("%d actions", len(ids))
	}
	parts := make([]string, 0, len(names))
	for _, name := range names {
		count := counts[name]
		if count > 1 {
			if name == "search" {
				name = "searches"
			} else {
				name += "s"
			}
		}
		parts = append(parts, fmt.Sprintf("%d %s", count, name))
	}
	return strings.Join(parts, " · ")
}
