// Package replay drives a synthetic coding session. It never executes a tool.
package replay

import (
	"fmt"
	"strconv"

	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

// Prompt is the synthetic user request shown in the workbench.
const Prompt = "Find out why session recovery fails. Show me the smallest fix."

// Response describes the work in the synthetic turn.
const Response = "I’ll trace the restore path, reproduce the failure and check the patch."

const patch = `--- a/engine/restore.go
+++ b/engine/restore.go
@@ -42,3 +42,4 @@
 func restore(s *Session) {
+	s.ReplayPending()
 	s.Resume()
 }`

// Row is an append-only occurrence with a replaceable preview and final state.
type Row struct {
	ID, Tool, Input, Output, Diff string
	Nested, Done, Failed          bool
	Millis                        int64
}

// Player is driven only by the window's update loop. Indexes stay stable until reset.
type Player struct {
	reducer                                                   *transcript.Reducer
	rows                                                      []Row
	limit, history, batch, phase, completed, failures, events int
	turn                                                      string
	finished                                                  bool
}

// New starts a paused scenario with an optional completed history of tool calls.
func New(history, calls int) (*Player, error) {
	p := &Player{reducer: transcript.NewReducer(), rows: make([]Row, 0, history+calls)}
	if history > 0 {
		if err := p.begin("archive", history); err != nil {
			return nil, err
		}
		for !p.finished {
			if err := p.Step(); err != nil {
				return nil, err
			}
		}
	}
	p.history = history
	if err := p.begin("recovery", history+calls); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Player) begin(turn string, limit int) error {
	p.turn, p.limit, p.batch, p.finished = turn, limit, len(p.rows), false
	p.completed, p.failures, p.events, p.phase = 0, 0, 0, 0
	for _, event := range []any{transcript.UserSubmitted{Text: Prompt}, transcript.TurnStarted{TurnID: turn}, transcript.AssistantDelta{TurnID: turn, Delta: Response}} {
		if _, err := p.reducer.Apply(event); err != nil {
			return fmt.Errorf("begin replay: %w", err)
		}
	}
	return nil
}

// Count includes the optional history. Calls and Completed describe the active turn.
func (p *Player) Count() int { return len(p.rows) }

// Calls returns the target call count for this turn.
func (p *Player) Calls() int { return p.limit - p.history }

// Completed counts settled calls in this turn.
func (p *Player) Completed() int { return p.completed }

// Failures counts failed calls in this turn.
func (p *Player) Failures() int { return p.failures }

// Events counts tool events accepted for the current turn.
func (p *Player) Events() int { return p.events }

// Done reports that the final turn boundary was accepted.
func (p *Player) Done() bool { return p.finished }

// Row resolves a stable occurrence in constant time without cloning the thread.
func (p *Player) Row(index int) Row { return p.rows[index] }

// Thread snapshots the canonical history for validation, not for frame rendering.
func (p *Player) Thread() transcript.Thread { return p.reducer.Thread() }

// Step opens up to four overlapping calls, streams two cumulative previews per
// call, then settles children before their parent. No wall clock is involved.
func (p *Player) Step() error {
	if p.finished {
		return nil
	}
	n := min(4, p.limit-p.batch)
	stage, offset := p.phase/n, p.phase%n
	if stage == 3 {
		offset = n - 1 - offset
	}
	i := p.batch + offset
	execID := "exec-" + strconv.Itoa(i)
	toolID := "slot-" + strconv.Itoa(offset) // intentionally reused each batch
	var event any
	var row Row
	if stage == 0 {
		row = scenario(i-p.history, offset)
		start := transcript.ToolStarted{TurnID: p.turn, ExecutionID: execID, ToolID: toolID, Name: row.Tool, Argument: row.Input, Input: row.Input, Sequence: i + 1}
		if row.Nested {
			start.ParentExecutionID = "exec-" + strconv.Itoa(p.batch)
			start.ParentToolID = "slot-0"
		}
		event = start
	} else {
		row = p.rows[i]
		switch stage {
		case 1, 2:
			row.Output = "running…"
			if stage == 2 {
				row.Output = output(i-p.history, offset)
			}
			event = transcript.ToolOutputUpdated{ExecutionID: execID, ToolID: toolID, Output: row.Output}
		case 3:
			row.Done, row.Failed, row.Millis = true, (i-p.history)%100 == 2, int64(9+(i*37)%800)
			end := transcript.ToolFinished{ExecutionID: execID, ToolID: toolID, DurationMS: row.Millis, Failed: row.Failed}
			if row.Failed {
				end.FailureKind = "execution"
			}
			event = end
		}
	}
	change, err := p.reducer.Apply(event)
	if err != nil {
		return fmt.Errorf("replay call %d: %w", i, err)
	}
	if !change.Changed() {
		return fmt.Errorf("unmatched %T for %s", event, execID)
	}
	if stage == 0 {
		row.ID = change.PrimaryEntryID
		p.rows = append(p.rows, row)
	} else {
		p.rows[i] = row
	}
	if row.Done {
		p.completed++
		if row.Failed {
			p.failures++
		}
		if row.Tool == "edit" {
			if _, err := p.reducer.Apply(transcript.DiffAdded{TurnID: p.turn, Path: "engine/restore.go", Diff: patch}); err != nil {
				return fmt.Errorf("record diff: %w", err)
			}
		}
	}
	p.events++
	p.phase++
	if p.phase == 4*n {
		p.batch += n
		p.phase = 0
		if p.batch == p.limit {
			if _, err := p.reducer.Apply(transcript.TurnFinished{TurnID: p.turn}); err != nil {
				return fmt.Errorf("end replay: %w", err)
			}
			p.finished = true
		}
	}
	return nil
}

func scenario(i, offset int) Row {
	switch offset {
	case 0:
		return Row{Tool: "program", Input: fmt.Sprintf("verify recovery  /  batch %03d", i/4+1)}
	case 1:
		return Row{Tool: "read", Input: "engine/restore.go:38–52", Nested: true}
	case 2:
		r := Row{Tool: "bash", Input: "go test ./engine -run TestResume", Nested: true}
		if i%100 == 2 {
			r.Diff = patch
		}
		return r
	default:
		if i%100 == 3 {
			return Row{Tool: "edit", Input: "engine/restore.go", Nested: true, Diff: patch}
		}
		return Row{Tool: "grep", Input: "ReplayPending · engine/", Nested: true}
	}
}

func output(i, offset int) string {
	switch offset {
	case 0:
		return "3 child operations inspected"
	case 1:
		return "func restore(s *Session) {\n    s.Resume()\n}"
	case 2:
		if i%100 == 2 {
			return "--- FAIL: TestResume\n    restore_test.go:48\n    want: 2 pending entries\n    got:  0\nFAIL    engine"
		}
		return "PASS\nok      engine    0.124s"
	default:
		if i%100 == 3 {
			return "Applied 1 insertion in engine/restore.go"
		}
		return "engine/restore.go:43: s.ReplayPending()"
	}
}
