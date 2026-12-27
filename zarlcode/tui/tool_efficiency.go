package tui

import (
	"fmt"

	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// ToolEfficiencyDiagnostics contains transient counts for the current or last
// root turn. Calls count accepted starts, including failures; stats count only
// successful program results carrying typed stats. Truncations count results
// with explicit typed flags, not text previews or inferred output loss.
type ToolEfficiencyDiagnostics struct {
	OuterCalls, ProgramCalls, NestedCalls                    int
	ProgramStatsReported, ParallelBatches, SingletonPrograms int
	TruncatedResults, RecoveryReads, RepeatedReadRequests    int
}

type efficiencyCall struct {
	name, parent string
	settled      bool
}

func (s *RunState) observeEfficiencyStart(e teasink.ToolStartedMsg) {
	if !s.acceptsActivity(e.TaskID, e.Depth) {
		return
	}
	key := toolEventKey(e.ExecutionID, e.ToolID)
	if key == "" {
		return
	}
	if _, seen := s.efficiencyCalls[key]; seen {
		return
	}
	parent := toolEventKey(e.ParentExecutionID, e.ParentToolID)
	if parent != "" {
		call, ok := s.efficiencyCalls[parent]
		if !ok || call.settled {
			return
		}
	}
	if s.efficiencyCalls == nil {
		s.efficiencyCalls = make(map[string]efficiencyCall)
	}
	s.efficiencyCalls[key] = efficiencyCall{name: e.ToolName, parent: parent}
	p := &s.performance.ToolEfficiency
	if e.ReadSignature != "" {
		if s.readSignatures == nil {
			s.readSignatures = make(map[string]struct{})
		}
		if _, repeated := s.readSignatures[e.ReadSignature]; repeated {
			p.RepeatedReadRequests++
		}
		s.readSignatures[e.ReadSignature] = struct{}{}
	}
	if parent != "" {
		p.NestedCalls++
	} else {
		p.OuterCalls++
		if e.ToolName == program.ToolName.String() {
			p.ProgramCalls++
		}
	}
}

func (s *RunState) observeEfficiencyFinish(taskID string, depth int, executionID, toolID, name string, result any, failed bool) {
	if !s.acceptsActivity(taskID, depth) {
		return
	}
	key := toolEventKey(executionID, toolID)
	call, ok := s.efficiencyCalls[key]
	if !ok || call.settled || call.name != name {
		return
	}
	if call.parent != "" && s.efficiencyCalls[call.parent].settled {
		return
	}
	call.settled = true
	s.efficiencyCalls[key] = call
	if failed {
		return
	}
	p := &s.performance.ToolEfficiency
	if name == program.ToolName.String() && call.parent == "" {
		if r, ok := result.(program.Result); ok {
			p.ProgramStatsReported++
			p.ParallelBatches += r.Stats.ParallelBatches
			if r.Stats.ToolCalls == 1 {
				p.SingletonPrograms++
			}
		}
	}
	if name == program.ToolNameOutputRead.String() || name == "result_get" {
		p.RecoveryReads++
	}
	truncated := false
	switch r := result.(type) {
	case code.GrepResult:
		truncated = r.Truncated
	case code.GlobResult:
		truncated = r.Truncated
	case code.FileMapResult:
		truncated = r.Payload.Truncated
	case code.RetrieveCodeResult:
		truncated = r.Payload.Truncated
		for _, chunk := range r.Payload.Chunks {
			truncated = truncated || chunk.Truncated
		}
	}
	if truncated {
		p.TruncatedResults++
	}
}

func toolEfficiencyLines(p ToolEfficiencyDiagnostics) []string {
	return []string{
		fmt.Sprintf("calls %d outer · %d program · %d nested", p.OuterCalls, p.ProgramCalls, p.NestedCalls),
		fmt.Sprintf("program stats %d/%d · batches %d · singletons %d", p.ProgramStatsReported, p.ProgramCalls, p.ParallelBatches, p.SingletonPrograms),
		fmt.Sprintf("typed truncations %d · recovery reads %d · repeat read requests %d", p.TruncatedResults, p.RecoveryReads, p.RepeatedReadRequests),
		"stats/truncation coverage partial; no inferred savings",
	}
}
