package session

import (
	json "encoding/json/v2"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"

	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

const resultLimit = 4096

func resultPreview(text string) string {
	if len(text) > resultLimit {
		cut := resultLimit
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	return displayText(text)
}

// restoreHistory projects the validated transcript, never the current provider
// target. A saved run is a historical observation, not a newly started task.
func (t *Thread) restoreHistory(entries []transcript.Entry) {
	t.projection = platformruntime.NewProjector()
	runs := make(map[string]platformruntime.Agent)
	owners := make(map[string]string)
	childSpawns := make(map[string]string)
	lastAnswer := make(map[string]int)
	var order []string
	var roots int
	for _, entry := range entries {
		p := entry.Payload
		id := entry.TurnID
		switch entry.Kind {
		case transcript.EntryKinds.ENTRYSUBAGENT:
			// A rejected reservation has no runner task ID. Keep distinct
			// reservations separate, even when provider tool IDs are reused.
			if id == "" {
				id = "reservation:" + entry.ID
			}
			childSpawns[id] = p.SpawnExecutionID
			state := "recorded"
			switch p.Subagent {
			case transcript.SubagentCompleted, transcript.SubagentFailed, transcript.SubagentInterrupted:
				state += " · " + string(p.Subagent)
			case transcript.SubagentRunning, transcript.SubagentPending:
				state += " · unfinished"
			}
			order = append(order, id)
			runs[id] = platformruntime.Agent{ID: id, TaskID: entry.TurnID, Name: displayText(p.AgentName), Provider: displayText(p.Provider), Model: displayText(p.Model), Purpose: displayText(p.Prompt), Status: state}
		case transcript.EntryKinds.ENTRYTOOLCALL, transcript.EntryKinds.ENTRYASSISTANTMESSAGE, transcript.EntryKinds.ENTRYSKILLS:
			if id == "" {
				continue
			}
			if _, ok := runs[id]; !ok && entry.ParentID == "" {
				roots++
				order = append(order, id)
				runs[id] = platformruntime.Agent{ID: id, TaskID: id, Name: fmt.Sprintf("Turn %d", roots), Status: "recorded"}
			}
			if entry.Kind == transcript.EntryKinds.ENTRYTOOLCALL && p.ExecutionID != "" {
				owners[p.ExecutionID] = id
			}
		}
	}
	diffOwners := savedDiffOwners(entries)
	var lastPolicy string
	for _, entry := range entries {
		p := entry.Payload
		id := entry.TurnID
		a, known := runs[id]
		switch entry.Kind {
		case transcript.EntryKinds.ENTRYCONTROLCHANGE:
			// Only consecutive root request policies establish a recorded
			// transition. They do not authorize changing the live runner.
			if _, child := childSpawns[id]; child || entry.ParentID != "" {
				continue
			}
			policy := p.Control.PolicyLabel
			if policy != "plan" && policy != "build" {
				continue
			}
			if lastPolicy != "" && policy != lastPolicy {
				t.history = append(t.history, message{"mode", "Recorded mode · " + lastPolicy + " → " + policy})
			}
			lastPolicy = policy
		case transcript.EntryKinds.ENTRYASSISTANTMESSAGE:
			segments := p.TextSegments()
			_, child := childSpawns[id]
			if known && len(segments) > 0 {
				a.Result = resultPreview(segments[len(segments)-1])
				if p.Interrupted && !child {
					a.Status = "recorded · interrupted"
				}
				runs[id] = a
			}
			if child || entry.ParentID != "" {
				continue
			}
			for _, segment := range segments {
				if segment == "" {
					continue
				}
				if known {
					lastAnswer[id] = len(t.history)
				}
				t.history = append(t.history, message{"zarlcode", segment})
			}
		case transcript.EntryKinds.ENTRYSKILLS:
			if known {
				a.Skills = displayText(strings.Join(p.Skills, ", "))
				runs[id] = a
			}
		case transcript.EntryKinds.ENTRYDIFF:
			t.recordChange(Change{Path: p.Path, Diff: displayText(p.Diff), File: "No file snapshot in saved transcript."}, diffOwners[entry.ID])
		default:
			t.restoreEntry(entry)
		}
	}
	for i, id := range order {
		a := runs[id]
		a.ParentID = owners[childSpawns[id]]
		t.projection.Restore(a, i+1)
		if index, ok := lastAnswer[id]; ok {
			t.linkResult(index, id)
		}
	}
}

// savedDiffOwners links only diffs that identify one saved edit occurrence.
// Entry order records starts; the tool's final revision records the outcome.
// The recorder writes diffs synchronously before that outcome is recorded.
func savedDiffOwners(entries []transcript.Entry) map[string]int {
	type edit struct {
		target            editTarget
		call              int
		success, priorEnd uint64
	}
	type link struct {
		diffID   string
		explicit bool
	}
	tools := make(map[string]edit)
	lastEnd := make(map[editTarget]uint64)
	linked := make(map[int]link)
	var call int
	for i, entry := range entries {
		p := entry.Payload
		switch entry.Kind {
		case transcript.EntryKinds.ENTRYTOOLCALL:
			call++ // Restoration projects exactly one call per saved tool entry.
			saved := edit{call: call}
			if classifyActivity(p.ToolName) == ActivityEdit && entry.TurnID != "" {
				task := editTarget{task: entry.TurnID}
				saved.target = editTarget{task: entry.TurnID}
				// apply_patch records paths from its patch, not a path field.
				if p.ToolName != "apply_patch" {
					saved.target.path = savedEditPath(p.ToolInput)
				}
				saved.priorEnd = max(lastEnd[saved.target], lastEnd[task])
				end := entry.Revision
				switch p.ToolState {
				case transcript.ToolSucceeded:
					saved.success = end
				case transcript.ToolFailed:
					// A failed tool may still have changed the file.
				default:
					end = math.MaxUint64 // No recorded completion bound.
				}
				lastEnd[saved.target] = max(lastEnd[saved.target], end)
			}
			tools[entry.ID] = saved
		case transcript.EntryKinds.ENTRYDIFF:
			saved, explicit := tools[entry.ParentID]
			if !explicit {
				// A subagent parent identifies the task, not an edit. For this
				// and parentless diffs, never search across another entry.
				if i == 0 {
					continue
				}
				saved = tools[entries[i-1].ID]
				if saved.success <= entry.Revision || saved.priorEnd >= entry.Revision {
					continue
				}
			}
			if saved.success == 0 || saved.target != (editTarget{task: entry.TurnID, path: p.Path}) {
				continue
			}
			// Each call can disclose only one revision; an explicit link
			// supersedes an inferred one without dropping either diff row.
			if previous, ok := linked[saved.call]; !ok || explicit && !previous.explicit {
				linked[saved.call] = link{diffID: entry.ID, explicit: explicit}
			}
		}
	}
	owners := make(map[string]int, len(linked))
	for call, link := range linked {
		owners[link.diffID] = call
	}
	return owners
}

// Only a valid, workspace-relative path in the structured input is evidence.
// A missing or unmatchable path leaves that edit a potential competing writer
// for its task, not a candidate owner. Never interpret the display hint.
func savedEditPath(input string) string {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(input), &args); err != nil || !filepath.IsLocal(args.Path) || filepath.Clean(args.Path) != args.Path || args.Path == "." || strings.ContainsRune(args.Path, 0) {
		return ""
	}
	return args.Path
}
