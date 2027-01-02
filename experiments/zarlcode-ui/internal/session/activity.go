package session

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// Both live and restored tool records must match the generator's file format
// before a path can become a preview source or label.
var generatedPNG = regexp.MustCompile(`^generated-image-[0-9a-f]{32}\.png$`)

// Call is the latest presentation of one occurrence, not the provider's reusable ID.
type Call struct {
	Key, Parent, Name, Hint, Input, Output, Failure string
	// ProgramDiagnostic is live-only. Older events and replay have no measured stage.
	ProgramDiagnostic string `json:"-"`
	// SkipReason records a live rejection before the nested executor was invoked.
	SkipReason string `json:"-"`
	TaskID     string
	Kind       ActivityKind
	Depth      int
	Children   []int
	// ChangeMessage indexes the recorded diff after this tool row. Zero means no link.
	ChangeMessage int
	Duration      time.Duration
	Done, Preview bool
	Revision      int
	Process, Exit string
	ImagePath     string // workspace-relative PNG from a successful generation
	target        editTarget
}

// The released diff recorder identifies a mutation by task and path, not tool ID.
type editTarget struct{ task, path string }

type recordedDiff struct {
	task   string
	change Change
}

type ActivityKind string

const (
	ActivityAgent   ActivityKind = "agent"
	ActivityControl ActivityKind = "control"
	ActivityBatch   ActivityKind = "tool-batch"
	ActivityRead    ActivityKind = "read"
	ActivitySearch  ActivityKind = "search"
	ActivityList    ActivityKind = "list"
	ActivityShell   ActivityKind = "shell"
	ActivityEdit    ActivityKind = "edit"
	ActivityImage   ActivityKind = "image"
	ActivityPlan    ActivityKind = "plan"
	ActivityProcess ActivityKind = "process"
	ActivityMCP     ActivityKind = "mcp"
	ActivityUnknown ActivityKind = "unknown"
)

// Change is a bounded, redacted snapshot from the harness's diff recorder.
type Change struct{ Path, Diff, File string }

type preview struct{ key string }
type finish struct {
	key, output, failure string
	programDiagnostic    string
	skipReason           string
	process, exit        string
	created              string
	duration             time.Duration
}

type activity struct {
	calls          []Call
	open           map[string]int
	byMessage      map[int]int
	latest         int
	files          [][]int // ordered message indices per distinct path
	snapshots      map[int]Change
	lastFile       int
	byPath         map[string]int
	plan           planSnapshot
	planCalls      []int
	planRevision   int
	lastPlanFailed bool
	workflowNotice workflowNotice
}

func executionKey(task, execution, tool string) string {
	if execution != "" {
		return execution
	}
	if tool != "" {
		return task + "\x00" + tool
	}
	return ""
}

// Keep large payloads out of the row index. Clip only at a UTF-8 boundary.
func bounded(text string) string {
	const limit = 64 << 10
	if len(text) <= limit {
		return text
	}
	cut := limit
	for !utf8.RuneStart(text[cut]) {
		cut--
	}
	return strings.Clone(text[:cut]) + "\n[preview truncated at 64 KiB]"
}

func classifyActivity(name string) ActivityKind {
	switch tools.ToolName(name) {
	case engine.ToolNameImageGenerate:
		return ActivityImage
	case code.ToolNameUpdatePlan, code.ToolNameSavePlan, code.ToolNameSavePlanAppend:
		return ActivityPlan
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case string(engine.ToolNameSetMode), "agent_spawn", "agent_await", "agent_status", "agent_stop", "list_agent_tasks", "agent_completion":
		return ActivityControl
	case "program":
		return ActivityBatch
	case "read":
		return ActivityRead
	case "grep", "glob", "retrieve_code":
		return ActivitySearch
	case "ls", "file_map":
		return ActivityList
	case "bash", "shell":
		return ActivityShell
	case "edit", "write", "write_append", "apply_patch":
		return ActivityEdit
	case "computer", "browser":
		return ActivityProcess
	case "mcp":
		return ActivityMCP
	default:
		return ActivityUnknown
	}
}
func displayText(text string) string {
	return bounded(transcript.EscapeToolInputControls(transcript.RedactToolInputText(tools.RedactSecrets(text))))
}
func filePreview(data []byte, missing bool) string {
	switch {
	case missing:
		return "[file deleted]"
	case len(data) == 0:
		return "[empty file]"
	case bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data):
		return "[binary file]"
	default:
		return displayText(string(data))
	}
}

func (t *Thread) project(event any) {
	switch e := event.(type) {
	case Call:
		if t.open == nil {
			t.open = make(map[string]int)
			t.byMessage = make(map[int]int)
		}
		if parent, ok := t.open[e.Parent]; ok {
			e.Depth = t.calls[parent-1].Depth + 1
			if !e.IsPlan() && !e.IsControl() {
				t.calls[parent-1].Children = append(t.calls[parent-1].Children, len(t.calls)+1)
				t.calls[parent-1].Revision++
			}
		}
		e.Kind = classifyActivity(e.Name)
		e.Revision = 1
		t.calls = append(t.calls, e)
		id := len(t.calls)
		if !e.IsPlan() && !e.IsControl() {
			t.latest = id
		}
		t.open[e.Key] = id
		if e.IsPlan() {
			t.planCalls = append(t.planCalls, id)
			t.planRevision++
			return
		}
		if !e.IsControl() {
			t.flushReply()
			t.latest = id
			t.byMessage[len(t.history)] = t.latest
			t.history = append(t.history, message{"tool", e.Name})
		}
	case preview:
		text := t.host.takePreview(e.key)
		if id, ok := t.open[e.key]; ok {
			call := t.calls[id-1]
			call.Output = transcript.ToolOutputPreview(text)
			call.Preview = true
			call.Revision++
			t.calls[id-1] = call
			if call.IsPlan() {
				t.planRevision++
			} else if !call.IsControl() {
				t.latest = id
			}
		}
	case finish:
		if id, ok := t.open[e.key]; ok {
			delete(t.open, e.key)
			call := t.calls[id-1]
			if e.output != "" {
				call.Output = e.output
				call.Preview = false
			}
			call.Failure, call.Duration, call.Done = e.failure, e.duration, true
			call.ProgramDiagnostic = e.programDiagnostic
			call.SkipReason = e.skipReason
			call.Process, call.Exit = e.process, e.exit
			if call.Kind == ActivityImage && e.failure == "" && generatedPNG.MatchString(e.created) {
				call.ImagePath = e.created
			}
			call.Revision++
			t.calls[id-1] = call
			if call.Name == string(engine.ToolNameLoadSkill) && call.Failure == "" && t.active != nil {
				t.projection.RecordSkill(call.TaskID, call.Hint)
			}
			if call.IsPlan() {
				t.planRevision++
				t.lastPlanFailed = call.Failure != ""
				return
			}
			if call.IsControl() {
				if call.Failure != "" {
					t.flushReply()
					t.byMessage[len(t.history)] = id
					t.history = append(t.history, message{"control failure", call.Name})
				}
				return
			}
			t.latest = id
		}
	case recordedDiff:
		t.recordChange(e.change, t.openEdit(editTarget{task: e.task, path: e.change.Path}))
	case Change:
		// Saved transcripts retain the diff but lack the live execution context.
		t.recordChange(e, 0)
	case planSnapshot:
		t.plan = e
		t.planRevision++
	}
}

func (t *Thread) openEdit(target editTarget) int {
	if target.task == "" || target.path == "" {
		return 0
	}
	var match int
	for _, id := range t.open {
		call := t.Tool(id)
		if call.Kind != ActivityEdit || call.target != target {
			continue
		}
		if match != 0 {
			return 0
		}
		match = id
	}
	return match
}

func (t *Thread) recordChange(change Change, owner int) {
	if t.byPath == nil {
		t.byPath = make(map[string]int)
		t.snapshots = make(map[int]Change)
	}
	t.flushReply()
	index := len(t.history)
	if owner != 0 {
		call := t.Tool(owner)
		call.ChangeMessage = index
		call.Revision++
		t.calls[owner-1] = call
	}
	file, exists := t.byPath[change.Path]
	if !exists {
		file = len(t.files)
		t.byPath[change.Path] = file
		t.files = append(t.files, nil)
	}
	t.files[file] = append(t.files[file], index)
	t.lastFile = file
	t.snapshots[index] = change
	t.history = append(t.history, message{"diff", change.Path})
}

// ChangeAt returns the recorded snapshot for a diff row, not the latest file revision.
func (t *Thread) ChangeAt(message int) Change { return t.snapshots[message] }

// LastFile returns the most recently changed path's position in the file list.
func (t *Thread) LastFile() int { return t.lastFile }

func (t *Thread) interruptOpenCalls() {
	for key := range t.open {
		t.project(finish{key: key, failure: "interrupted"})
	}
}

// CallAt returns a one-based occurrence handle, or zero for a non-tool row.
func (t *Thread) CallAt(message int) int { return t.byMessage[message] }

// LatestCall returns the most recently updated call handle, zero if none.
func (t *Thread) LatestCall() int { return t.latest }

// CallCount includes hidden coordination and plan calls. Handles are one-based.
func (t *Thread) CallCount() int { return len(t.calls) }

// Tool returns a read-only value snapshot of a call.
func (t *Thread) Tool(id int) Call { return t.calls[id-1] }

// FileCount reports the number of distinct changed paths.
func (t *Thread) FileCount() int { return len(t.files) }

// File returns the most recent recorded change to the indexed file.
func (t *Thread) File(index int) Change {
	messages := t.files[index]
	return t.ChangeAt(messages[len(messages)-1])
}

// FileRevisions returns the recorded message indices for one exact path,
// oldest first. Each index resolves to the original snapshot with ChangeAt.
func (t *Thread) FileRevisions(index int) []int { return slices.Clone(t.files[index]) }

// FileIndex resolves an existing change by path.
func (t *Thread) FileIndex(path string) int { return t.byPath[path] }

// IsPlan identifies the harness operations displayed exclusively in Plan.
func (c Call) IsPlan() bool {
	switch tools.ToolName(c.Name) {
	case code.ToolNameUpdatePlan, code.ToolNameSavePlan, code.ToolNameSavePlanAppend:
		return true
	}
	return false
}

// IsControl identifies orchestration calls that belong in the activity ledger,
// not as inline conversation content.
func (c Call) IsControl() bool {
	return c.Kind == ActivityControl || (c.Kind == "" && classifyActivity(c.Name) == ActivityControl)
}

// RunningCall returns the newest running occurrence, independently of UI selection.
func (t *Thread) RunningCall() (Call, int) {
	id := 0
	for _, v := range t.open {
		id = max(id, v)
	}
	if id == 0 {
		return Call{}, 0
	}
	return t.Tool(id), len(t.open)
}

// Processes snapshots this session's own harness-managed background processes.
func (t *Thread) Processes() []code.ProcessInfo {
	if t.live == nil {
		return nil
	}
	return t.live.ProcessList()
}
